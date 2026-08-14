package serverutil_test

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedserverutil "github.com/fv-fer/emptio/internal/pkg/serverutil"
)

func freePort(t *testing.T) int {
	t.Helper()
	for i := 0; i < 10; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			continue
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		return port
	}
	t.Fatal("could not find a free port")
	return 0
}

func waitHTTP(t *testing.T, url string, wantStatus int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		resp, err := http.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == wantStatus {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s: never got status %d (last err %v)", url, wantStatus, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunLifecycle(t *testing.T) {
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	t.Setenv("LISTEN_ADDR", addr)

	var (
		mu            sync.Mutex
		routesCalled  bool
		onStartCalled bool
		hookOrder     []string
	)

	opts := sharedserverutil.Options{
		ServiceName: "test-svc",
		Routes: func(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger) {
			mu.Lock()
			routesCalled = true
			mu.Unlock()
			mux.HandleFunc("/ping-test", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
		},
		OnStart: func(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error {
			mu.Lock()
			onStartCalled = true
			mu.Unlock()
			return nil
		},
		ShutdownHooks: []sharedserverutil.ShutdownHook{
			func(ctx context.Context) error {
				mu.Lock()
				hookOrder = append(hookOrder, "a")
				mu.Unlock()
				return nil
			},
			func(ctx context.Context) error {
				mu.Lock()
				hookOrder = append(hookOrder, "b")
				mu.Unlock()
				return nil
			},
		},
	}

	done := make(chan error, 1)
	go func() { done <- sharedserverutil.Run(opts) }()

	base := "http://" + addr
	waitHTTP(t, base+"/healthz", http.StatusOK, 5*time.Second)
	waitHTTP(t, base+"/ready", http.StatusOK, 5*time.Second)
	waitHTTP(t, base+"/metrics", http.StatusOK, 5*time.Second)
	waitHTTP(t, base+"/ping-test", http.StatusNoContent, 5*time.Second)

	// Routes/OnStart hooks ran before the server started serving.
	mu.Lock()
	routesOK, startOK := routesCalled, onStartCalled
	mu.Unlock()
	if !routesOK {
		t.Error("Routes callback was not invoked")
	}
	if !startOK {
		t.Error("OnStart was not invoked")
	}

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("kill: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after SIGTERM")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(hookOrder) != 2 || hookOrder[0] != "a" || hookOrder[1] != "b" {
		t.Errorf("shutdown hooks ran in order %v, want [a b]", hookOrder)
	}
}

func TestRunOnStartError(t *testing.T) {
	t.Setenv("LISTEN_ADDR", fmt.Sprintf("127.0.0.1:%d", freePort(t)))

	opts := sharedserverutil.Options{
		ServiceName: "test-svc",
		OnStart: func(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error {
			return fmt.Errorf("boom")
		},
	}

	if err := sharedserverutil.Run(opts); err == nil || err.Error() != "boom" {
		t.Fatalf("Run err = %v, want %q", err, "boom")
	}
}
