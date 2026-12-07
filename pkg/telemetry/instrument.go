package telemetry

import (
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"go.opentelemetry.io/contrib/instrumentation/github.com/aws/aws-sdk-go-v2/otelaws"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
)

// HTTPHandler traces and measures every request to h except Kubernetes probes, which arrive every
// few seconds and would bury real requests (and skew request and error rates).
//
// Span names and the http.route metric label use the ServeMux pattern ("GET /api/users/{id}"),
// never the raw path, so user IDs never become label values.
func HTTPHandler(h http.Handler) http.Handler {
	return otelhttp.NewHandler(h, "http",
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz" && r.URL.Path != "/readyz"
		}),
	)
}

// GRPCServerOption traces and measures incoming gRPC calls, except health checks (the
// Kubernetes gRPC probes).
func GRPCServerOption() grpc.ServerOption {
	return grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithFilter(filters.Not(filters.HealthCheck()))))
}

// GRPCDialOption traces outgoing gRPC calls and sends the trace context in the call's metadata.
func GRPCDialOption() grpc.DialOption {
	return grpc.WithStatsHandler(otelgrpc.NewClientHandler())
}

// InstrumentAWS traces the AWS SDK calls (SNS, SQS, S3, DynamoDB) made with clients built from
// cfg, when they are part of a request or message being handled (see ChildSpansOnly).
func InstrumentAWS(cfg *aws.Config) {
	otelaws.AppendMiddlewares(&cfg.APIOptions, otelaws.WithTracerProvider(ChildSpansOnly()))
}
