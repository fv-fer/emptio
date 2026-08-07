// Package logging provides a structured JSON slog logger with a service name tag.
package logging

import (
	"log/slog"
	"os"
)

func New(serviceName string) *slog.Logger {
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	return slog.New(h).With("service", serviceName)
}
