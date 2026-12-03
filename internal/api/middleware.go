package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/ids"
	"mar-backend/internal/platform/logging"
)

// HeaderRequestID is the correlation header, for both input and output.
const HeaderRequestID = "X-Request-ID"

const maxTenantLen = 128

// RequestIDMiddleware resolves the request identifier: it reuses the input one
// if it is a valid UUID and, otherwise, generates a new one. The value is
// propagated in the context and returned in the response header.
func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := strings.TrimSpace(c.GetHeader(HeaderRequestID))
		if !ids.Valid(requestID) {
			requestID = ids.New()
		}

		ctx := logging.WithRequestID(c.Request.Context(), requestID)
		c.Request = c.Request.WithContext(ctx)
		c.Header(HeaderRequestID, requestID)

		c.Next()
	}
}

// TenantMiddleware resolves the request tenant from the configured header. It is
// an extension point: once the corporate authentication requirements are
// defined, it will be replaced by the authenticated identity. The absence of the
// tenant is an authentication error (401).
func TenantMiddleware(cfg config.TenancyConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenant := strings.TrimSpace(c.GetHeader(cfg.Header))
		if tenant == "" && !cfg.RequireHeader {
			tenant = strings.TrimSpace(cfg.DevTenant)
		}

		if tenant == "" {
			respondError(c, nil, apierr.New(apierr.CodeUnauthenticated,
				"missing the header "+cfg.Header+" that identifies the tenant").
				WithOp("tenant"))
			return
		}
		if !validTenant(tenant) {
			respondError(c, nil, apierr.New(apierr.CodeInvalidArgument,
				"the tenant has an invalid format").
				WithDetail("header", cfg.Header))
			return
		}

		ctx := logging.WithTenantID(c.Request.Context(), tenant)
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

// RecoveryMiddleware converts any panic into a 500 response following the error
// schema, without leaking the stack trace to the client.
func RecoveryMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, recovered any) {
		logger.ErrorContext(c.Request.Context(), "recovered panic",
			slog.Any("panic", recovered),
			slog.String("method", c.Request.Method),
			slog.String("path", c.Request.URL.Path),
		)
		respondError(c, logger, apierr.Internal())
	})
}

// AccessLogMiddleware logs each handled request with its correlation fields and
// a severity matching the response status.
func AccessLogMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()

		c.Next()

		ctx := c.Request.Context()
		status := c.Writer.Status()
		logging.Enrich(ctx, logger).LogAttrs(ctx, levelForStatus(status),
			"request handled",
			slog.String("method", c.Request.Method),
			slog.String("path", c.Request.URL.Path),
			slog.Int("status", status),
			slog.Int("bytes", c.Writer.Size()),
			slog.Duration("latency", time.Since(start)),
		)
	}
}

// TimeoutMiddleware bounds the time of each request. Handlers must respect the
// cancelled context to stop work in progress.
func TimeoutMiddleware(timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if timeout <= 0 {
			c.Next()
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()

		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func levelForStatus(status int) slog.Level {
	switch {
	case status >= http.StatusInternalServerError:
		return slog.LevelError
	case status >= http.StatusBadRequest:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

// validTenant accepts short tenant identifiers without characters that could be
// injected into storage paths.
func validTenant(s string) bool {
	if len(s) == 0 || len(s) > maxTenantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch >= 'a' && ch <= 'z',
			ch >= 'A' && ch <= 'Z',
			ch >= '0' && ch <= '9',
			ch == '-', ch == '_', ch == '.':
		default:
			return false
		}
	}
	return true
}
