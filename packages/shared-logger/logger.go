// Package sharedlogger provides the heitsi platform's single structured-logging
// primitive: a log/slog JSON handler plus a correlation-ID HTTP middleware
// (OBS-02). Every service constructs its base logger via New and wraps its
// router with CorrelationID so that a correlation_id propagates from the inbound
// request through to every log line.
//
// It replaces pakacha's zerolog wrapper entirely: code logs slog-style
// (logger.Info("msg", "key", val)), not zerolog printf-style.
package sharedlogger

import (
	"io"
	"log/slog"
	"os"
	"strings"
)

// New returns a JSON-handler-backed *slog.Logger writing to os.Stdout at the
// given level. Recognised levels are debug/info/warn/error (case-insensitive);
// anything else defaults to info.
func New(level string) *slog.Logger {
	return NewWithWriter(level, os.Stdout)
}

// NewWithWriter is like New but writes to an arbitrary io.Writer. It exists so
// tests can point the logger at a bytes.Buffer and assert on emitted JSON
// without capturing os.Stdout.
func NewWithWriter(level string, w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: parseLevel(level)}))
}

// parseLevel maps a level string to a slog.Level, defaulting to Info.
func parseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
