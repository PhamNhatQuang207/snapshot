package telemetry

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"
)

func testMux() *http.ServeMux {
	mux := http.NewServeMux()
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }
	mux.HandleFunc("GET /healthz", ok)
	mux.HandleFunc("GET /readyz", ok)
	mux.HandleFunc("GET /api/users/{id}", ok)
	return mux
}

func TestHTTPHandlerSkipsProbes(t *testing.T) {
	rec, _ := useTestProviders(t)
	h := HTTPHandler(testMux())
	for _, path := range []string{"/healthz", "/readyz", "/api/users/abc"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1 (probes must not be traced)", len(spans))
	}
	if spans[0].Name() != "GET /api/users/{id}" {
		t.Errorf("span name = %q, want the route pattern", spans[0].Name())
	}
}

func TestHTTPHandlerRouteLabelIsPattern(t *testing.T) {
	_, reader := useTestProviders(t)
	h := HTTPHandler(testMux())
	for _, path := range []string{"/api/users/abc", "/api/users/def", "/nope/1", "/nope/2"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	routes := map[string]uint64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "http.server.request.duration" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Histogram[float64]).DataPoints {
				route, _ := dp.Attributes.Value(attribute.Key("http.route"))
				routes[route.AsString()] += dp.Count
			}
		}
	}
	if routes["/api/users/{id}"] != 2 {
		t.Errorf("route series = %v, want both user requests under /api/users/{id}", routes)
	}
	for route := range routes {
		if strings.Contains(route, "abc") || strings.Contains(route, "def") || strings.Contains(route, "/nope/") {
			t.Errorf("raw path %q became a label value: %v", route, routes)
		}
	}
}

func TestGRPCServerSkipsHealthChecks(t *testing.T) {
	rec, _ := useTestProviders(t)
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(GRPCServerOption())
	grpc_health_v1.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := grpc_health_v1.NewHealthClient(conn).Check(context.Background(), &grpc_health_v1.HealthCheckRequest{}); err != nil {
		t.Fatal(err)
	}
	srv.GracefulStop()
	if n := len(rec.Ended()); n != 0 {
		t.Fatalf("got %d spans for a health check, want 0", n)
	}
}
