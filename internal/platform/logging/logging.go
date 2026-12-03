// Package logging centralizes structured logging and the propagation of
// correlation fields (request_id, tenant_id, job_id) through the context.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Config describes the logging.
type Config struct {
	Level       string
	Format      string
	ServiceName string
	Env         string
}

// New builds a logger with the given configuration. It writes to out.
func New(cfg Config, out io.Writer) *slog.Logger {
	if out == nil {
		out = os.Stdout
	}

	opts := &slog.HandlerOptions{Level: parseLevel(cfg.Level)}

	var handler slog.Handler
	if strings.EqualFold(cfg.Format, "text") {
		handler = slog.NewTextHandler(out, opts)
	} else {
		handler = slog.NewJSONHandler(out, opts)
	}

	logger := slog.New(handler)
	attrs := make([]any, 0, 2)
	if cfg.ServiceName != "" {
		attrs = append(attrs, slog.String("service", cfg.ServiceName))
	}
	if cfg.Env != "" {
		attrs = append(attrs, slog.String("env", cfg.Env))
	}
	if len(attrs) > 0 {
		logger = logger.With(attrs...)
	}
	return logger
}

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

type ctxKey int

const (
	requestIDKey ctxKey = iota
	tenantIDKey
	jobIDKey
	loggerKey
)

// WithRequestID annotates the request identifier in the context.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestID retrieves the request identifier, or an empty string if it does not exist.
func RequestID(ctx context.Context) string { return stringFrom(ctx, requestIDKey) }

// WithTenantID annotates the tenant in the context.
func WithTenantID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, tenantIDKey, id)
}

// TenantID retrieves the tenant, or an empty string if it does not exist.
func TenantID(ctx context.Context) string { return stringFrom(ctx, tenantIDKey) }

// WithJobID annotates the job in the context.
func WithJobID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, jobIDKey, id)
}

// JobID retrieves the job, or an empty string if it does not exist.
func JobID(ctx context.Context) string { return stringFrom(ctx, jobIDKey) }

// With associates a logger with the context.
func With(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey, logger)
}

// From retrieves the logger associated with the context; if there is none, it
// returns the slog default logger.
func From(ctx context.Context) *slog.Logger {
	if logger, ok := ctx.Value(loggerKey).(*slog.Logger); ok && logger != nil {
		return logger
	}
	return slog.Default()
}

// Enrich adds to base the correlation fields present in the context.
// Missing fields are omitted to avoid noise.
func Enrich(ctx context.Context, base *slog.Logger) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	attrs := make([]any, 0, 3)
	if id := RequestID(ctx); id != "" {
		attrs = append(attrs, slog.String("request_id", id))
	}
	if id := TenantID(ctx); id != "" {
		attrs = append(attrs, slog.String("tenant_id", id))
	}
	if id := JobID(ctx); id != "" {
		attrs = append(attrs, slog.String("job_id", id))
	}
	if len(attrs) == 0 {
		return base
	}
	return base.With(attrs...)
}

func stringFrom(ctx context.Context, key ctxKey) string {
	value, ok := ctx.Value(key).(string)
	if !ok {
		return ""
	}
	return value
}
