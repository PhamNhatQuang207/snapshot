package telemetry

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
)

// restoreGlobals puts back the global providers Setup replaces, so tests don't leak into each other.
func restoreGlobals(t *testing.T) {
	t.Helper()
	tp, mp, prop := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(tp)
		otel.SetMeterProvider(mp)
		otel.SetTextMapPropagator(prop)
	})
}

func TestSetupWithUnreachableCollector(t *testing.T) {
	restoreGlobals(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")

	start := time.Now()
	tel, err := Setup(context.Background(), "test-service")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Setup took %v with a dead collector, want < 1s", d)
	}

	ctx, span := Tracer().Start(context.Background(), "op")
	tel.Logger.InfoContext(ctx, "hello")
	span.End()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start = time.Now()
	_ = tel.Shutdown(shutdownCtx) // an export error is expected; only the time limit matters
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("Shutdown took %v, want within the 3s budget", d)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestServeMetricsExposesCounter(t *testing.T) {
	restoreGlobals(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	tel, err := Setup(context.Background(), "test-service")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })

	counter, err := Meter().Int64Counter("snapshot.test")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(context.Background(), 1)

	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- tel.ServeMetrics(ctx, addr) }()

	var body string
	deadline := time.Now().Add(2 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/metrics")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			body = string(b)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("metrics server never answered: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	found := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "snapshot_test_total") && strings.HasSuffix(line, " 1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("metrics body has no snapshot_test_total = 1 line:\n%s", body)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeMetrics returned %v, want nil after cancel", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeMetrics did not stop after cancel")
	}
}
