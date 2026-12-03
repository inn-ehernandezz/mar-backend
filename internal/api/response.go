// Package httpapi composes the HTTP transport layer: router, middleware,
// responses, and server lifecycle. It does not contain business logic.
package api

import (
	"log/slog"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/logging"
)

// ErrorResponse is the API's single error schema. Internal details
// (causes, SDK errors) are never serialized.
type ErrorResponse struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details,omitempty"`
	RequestID string         `json:"request_id,omitempty"`
}

// respondError translates any error into the API schema and logs it.
// The log keeps the full cause; the response keeps only the safe parts.
func respondError(c *gin.Context, logger *slog.Logger, err error) {
	ctx := c.Request.Context()
	apiErr := apierr.From(err)
	if logger == nil {
		logger = logging.From(ctx)
	}

	switch {
	case apiErr.Code == apierr.CodeInternal:
		logger.ErrorContext(ctx, "internal service error",
			slog.String("op", apiErr.Op),
			slog.Any("error", apiErr.Cause),
		)
	case apiErr.Cause != nil:
		logger.WarnContext(ctx, "request rejected",
			slog.String("code", string(apiErr.Code)),
			slog.String("op", apiErr.Op),
			slog.Any("error", apiErr.Cause),
		)
	}

	c.AbortWithStatusJSON(apierr.HTTPStatus(apiErr.Code), ErrorResponse{
		Code:      string(apiErr.Code),
		Message:   apiErr.Message,
		Details:   apiErr.Details,
		RequestID: logging.RequestID(ctx),
	})
}

// respondStatusError emits an error with explicit HTTP status and code.
func respondStatusError(c *gin.Context, status int, code apierr.Code, message string) {
	c.AbortWithStatusJSON(status, ErrorResponse{
		Code:      string(code),
		Message:   message,
		RequestID: logging.RequestID(c.Request.Context()),
	})
}
