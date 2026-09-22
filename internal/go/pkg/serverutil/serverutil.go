// Package serverutil bootstraps an HTTP service: config, logging, signals,
// mux, health/metrics endpoints, middleware chain, graceful shutdown.
package serverutil

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	"github.com/fv-fer/emptio/internal/pkg/health"
	"github.com/fv-fer/emptio/internal/pkg/middleware"
)

// newLogger is the process's one log sink: JSON on stdout, tagged with the service
// name so a line from a mixed-up container is still attributable, at Info because
// everything this platform logs below that is noise or a temporary investigation.
func newLogger(serviceName string) *slog.Logger {
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	return slog.New(h).With("service", serviceName)
}

type ShutdownHook func(ctx context.Context) error

type Options struct {
	ServiceName string
	// Routes registers application routes on the mux (health/ready/metrics are
	// already registered). Runs before the server starts listening.
	Routes func(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger)
	// OnStart runs after the server is listening. Return an error to abort.
	OnStart func(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error
	// ShutdownHooks run in order during graceful shutdown.
	ShutdownHooks []ShutdownHook
}

// Run blocks until SIGINT/SIGTERM, then shuts down gracefully.
func Run(opts Options) error {
	cfg := sharedconfig.Load()
	logger := newLogger(opts.ServiceName)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health.Handler)
	mux.HandleFunc("/ready", health.ReadyHandler)
	mux.HandleFunc("/metrics", health.MetricsHandler)
	if opts.Routes != nil {
		opts.Routes(mux, cfg, logger)
	}

	handler := middleware.Metrics(opts.ServiceName)(
		middleware.RequestID(
			middleware.Logger(logger,
				middleware.CORS(
					middleware.JSONContentType(mux)))))

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	logger.Info("listening", "addr", cfg.ListenAddr)

	if opts.OnStart != nil {
		if err := opts.OnStart(ctx, cfg, logger); err != nil {
			logger.Error("onstart failed", "error", err)
			return err
		}
	}

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown", "error", err)
	}
	for _, hook := range opts.ShutdownHooks {
		if hook == nil {
			continue
		}
		if err := hook(shutdownCtx); err != nil {
			logger.Error("shutdown hook", "error", err)
		}
	}
	logger.Info("stopped")
	return nil
}
