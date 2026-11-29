package httpserver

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

func slowServer(delay time.Duration) *http.Server {
	return &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		_, _ = io.WriteString(w, "done")
	})}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func TestRun_DrainsInFlightRequestOnCancel(t *testing.T) {
	ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- serve(ctx, slowServer(300*time.Millisecond), ln, 5*time.Second) }()

	body := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		body <- string(b)
	}()

	time.Sleep(50 * time.Millisecond) // request is now in flight
	cancel()                          // simulate SIGTERM

	if got := <-body; got != "done" {
		t.Fatalf("in-flight response = %q, want done", got)
	}
	if err := <-runErr; err != nil {
		t.Fatalf("Run returned %v, want nil", err)
	}
}

func TestRun_ReturnsErrorWhenShutdownTimesOut(t *testing.T) {
	ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- serve(ctx, slowServer(2*time.Second), ln, 100*time.Millisecond) }()

	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err == nil {
			resp.Body.Close()
		}
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	if err := <-runErr; err == nil {
		t.Fatal("Run returned nil, want shutdown timeout error")
	}
}

func TestRunWithGRPC_DrainsHTTPAndShutsDownGRPC(t *testing.T) {
	httpLn := listen(t)
	grpcLn := listen(t)

	grpcSrv := grpc.NewServer()
	hs := health.NewServer()
	hs.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	grpc_health_v1.RegisterHealthServer(grpcSrv, hs)

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() {
		runErr <- serveWithGRPC(ctx, slowServer(250*time.Millisecond), httpLn, grpcSrv, grpcLn, 5*time.Second)
	}()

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

	body := make(chan string, 1)
	go func() {
		r, err := http.Get("http://" + httpLn.Addr().String())
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		body <- string(b)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	if got := <-body; got != "done" {
		t.Fatalf("in-flight HTTP response = %q, want done", got)
	}
	if err := <-runErr; err != nil {
		t.Fatalf("serveWithGRPC returned %v, want nil", err)
	}
}
