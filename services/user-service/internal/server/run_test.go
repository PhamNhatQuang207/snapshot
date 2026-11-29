package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

func listenTCP(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func TestRun_DrainsHTTPAndShutsDownGRPCOnCancel(t *testing.T) {
	httpLn := listenTCP(t)
	grpcLn := listenTCP(t)

	httpSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(250 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})}
	grpcSrv := grpc.NewServer()
	hs := health.NewServer()
	hs.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	grpc_health_v1.RegisterHealthServer(grpcSrv, hs)

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() {
		runErr <- serve(ctx, httpSrv, httpLn, grpcSrv, grpcLn, 5*time.Second)
	}()

	// Verify gRPC responds before shutdown.
	conn, err := grpc.NewClient(grpcLn.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	hc := grpc_health_v1.NewHealthClient(conn)
	resp, err := hc.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	if err != nil || resp.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("grpc health = (%v, %v), want SERVING", resp, err)
	}

	// Start an in-flight HTTP request, then trigger graceful shutdown.
	httpBody := make(chan string, 1)
	go func() {
		r, err := http.Get("http://" + httpLn.Addr().String())
		if err != nil {
			httpBody <- "error: " + err.Error()
			return
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		httpBody <- string(b)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	if got := <-httpBody; got != "done" {
		t.Fatalf("in-flight HTTP response = %q, want done", got)
	}
	if err := <-runErr; err != nil {
		t.Fatalf("serve returned %v, want nil", err)
	}
}
