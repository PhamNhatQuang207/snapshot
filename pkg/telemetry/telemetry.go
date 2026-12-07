// Package telemetry sets up OpenTelemetry (traces, metrics, logs) for Snapshot's Go services.
//
// Traces and logs are pushed over OTLP to an OpenTelemetry Collector, which forwards them to
// Tempo and Loki. Metrics are pulled: Prometheus scrapes /metrics on a separate port. All
// exporter settings come from the standard OTEL_* environment variables.
package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// scope names the code that creates our own spans and metrics.
const scope = "github.com/PhamNhatQuang207/snapshot"

// propagator writes and reads W3C trace context (the traceparent and tracestate headers).
var propagator = propagation.TraceContext{}

// Telemetry holds what Setup started. Call Shutdown before the process exits.
type Telemetry struct {
	Logger *slog.Logger

	registry  *prometheus.Registry
	shutdowns []func(context.Context) error
}

// Setup installs the global tracer, meter and (when exporting) logger providers.
//
// OTEL_SERVICE_NAME overrides serviceName. When OTEL_EXPORTER_OTLP_ENDPOINT is empty, traces and
// logs are not exported, but spans are still created, so trace IDs still flow through calls,
// events and log lines. Setup never waits for the collector: a dead collector costs dropped
// telemetry, never a failed or slow request.
func Setup(ctx context.Context, serviceName string) (*Telemetry, error) {
	// Later options win, so OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES override the default name.
	res, err := resource.New(ctx,
		resource.WithAttributes(attribute.String("service.name", serviceName)),
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
	)
	if err != nil {
		return nil, err
	}

	t := &Telemetry{registry: prometheus.NewRegistry()}
	t.registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	// A registry per Setup (not Prometheus's global one) so Setup can run more than once in tests.
	promExporter, err := otelprom.New(otelprom.WithRegisterer(t.registry))
	if err != nil {
		return nil, err
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(promExporter))
	t.shutdowns = append(t.shutdowns, mp.Shutdown)

	exporting := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != ""
	tpOpts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	var extra []slog.Handler
	if exporting {
		// Both exporters connect lazily and send in the background, in batches.
		traceExporter, err := otlptracegrpc.New(ctx)
		if err != nil {
			return nil, err
		}
		tpOpts = append(tpOpts, sdktrace.WithBatcher(traceExporter))

		logExporter, err := otlploggrpc.New(ctx)
		if err != nil {
			return nil, err
		}
		lp := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewBatchProcessor(logExporter)))
		global.SetLoggerProvider(lp)
		t.shutdowns = append(t.shutdowns, lp.Shutdown)
		extra = append(extra, otelslog.NewHandler(scope, otelslog.WithLoggerProvider(lp)))
	}
	tp := sdktrace.NewTracerProvider(tpOpts...)
	// The tracer provider flushes first: its spans matter most when debugging a shutdown.
	t.shutdowns = append([]func(context.Context) error{tp.Shutdown}, t.shutdowns...)

	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagator)

	t.Logger = NewLogger(os.Stdout, extra...)
	return t, nil
}

// Shutdown flushes buffered spans and logs and stops the providers. ctx bounds how long it may
// take; services give it 3 seconds so the pod still stops inside its grace period.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	var errs []error
	for _, shutdown := range t.shutdowns {
		errs = append(errs, shutdown(ctx))
	}
	return errors.Join(errs...)
}

// ServeMetrics serves Prometheus metrics at /metrics on addr until ctx ends. It is a separate
// server from the API so metrics are never reachable through the public load balancer.
func (t *Telemetry) ServeMetrics(ctx context.Context, addr string) error {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(t.registry, promhttp.HandlerOpts{}))
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errCh; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Tracer returns the tracer for Snapshot's own spans (outbox publish, event processing).
func Tracer() trace.Tracer { return otel.Tracer(scope) }

// Meter returns the meter for Snapshot's own metrics.
func Meter() metric.Meter { return otel.Meter(scope) }
