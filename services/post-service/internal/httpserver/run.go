// Package httpserver runs an http.Server (and optional grpc.Server) until its context is cancelled, then drains cleanly.
package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"
)

// Run serves srv on srv.Addr until ctx is cancelled (e.g. on SIGTERM during a
// Kubernetes rolling update), then stops accepting new connections and waits up to
// shutdownTimeout for in-flight requests to finish.
func Run(ctx context.Context, srv *http.Server, shutdownTimeout time.Duration) error {
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	return serve(ctx, srv, ln, shutdownTimeout)
}

func serve(ctx context.Context, srv *http.Server, ln net.Listener, shutdownTimeout time.Duration) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		return err // listener failed before any shutdown was requested
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// RunWithGRPC binds both HTTP and gRPC listeners, serves concurrently until ctx is cancelled
// (or either fails), and gracefully shuts down both within shutdownTimeout.
func RunWithGRPC(ctx context.Context, httpSrv *http.Server, grpcSrv *grpc.Server, grpcAddr string, shutdownTimeout time.Duration) error {
	httpLn, err := net.Listen("tcp", httpSrv.Addr)
	if err != nil {
		return err
	}
	grpcLn, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		_ = httpLn.Close()
		return err
	}
	return serveWithGRPC(ctx, httpSrv, httpLn, grpcSrv, grpcLn, shutdownTimeout)
}

func serveWithGRPC(ctx context.Context, httpSrv *http.Server, httpLn net.Listener, grpcSrv *grpc.Server, grpcLn net.Listener, shutdownTimeout time.Duration) error {
	httpErr := make(chan error, 1)
	grpcErr := make(chan error, 1)

	go func() { httpErr <- httpSrv.Serve(httpLn) }()
	go func() { grpcErr <- grpcSrv.Serve(grpcLn) }()

	select {
	case err := <-httpErr:
		grpcSrv.Stop()
		<-grpcErr
		return err
	case err := <-grpcErr:
		_ = httpSrv.Close()
		<-httpErr
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	var wg sync.WaitGroup
	var shutdownErr error
	var mu sync.Mutex

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			mu.Lock()
			shutdownErr = errors.Join(shutdownErr, err)
			mu.Unlock()
		}
		if err := <-httpErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			mu.Lock()
			shutdownErr = errors.Join(shutdownErr, err)
			mu.Unlock()
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		done := make(chan struct{})
		go func() {
			grpcSrv.GracefulStop()
			close(done)
		}()
		select {
		case <-done:
		case <-shutdownCtx.Done():
			grpcSrv.Stop()
			<-done
			mu.Lock()
			shutdownErr = errors.Join(shutdownErr, shutdownCtx.Err())
			mu.Unlock()
		}
		if err := <-grpcErr; err != nil {
			mu.Lock()
			shutdownErr = errors.Join(shutdownErr, err)
			mu.Unlock()
		}
	}()

	wg.Wait()
	return shutdownErr
}
