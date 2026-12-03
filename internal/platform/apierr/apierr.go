// Package apierr defines a single taxonomy of API errors and their mapping
// to HTTP codes. Internal details (causes, SDK errors) are never
// exposed to the client.
package apierr

import (
	"errors"
	"fmt"
	"net/http"
)

// Code identifies the error class in a stable way for clients.
type Code string

const (
	CodeInvalidArgument      Code = "invalid_argument"
	CodeUnauthenticated      Code = "unauthenticated"
	CodePermissionDenied     Code = "permission_denied"
	CodeNotFound             Code = "not_found"
	CodeMethodNotAllowed     Code = "method_not_allowed"
	CodeConflict             Code = "conflict"
	CodeCanceled             Code = "canceled"
	CodeDeadlineExceeded     Code = "deadline_exceeded"
	CodeUnsupportedMediaType Code = "unsupported_media_type"
	CodeResourceExhausted    Code = "resource_exhausted"
	CodeFailedPrecondition   Code = "failed_precondition"
	CodeNotImplemented       Code = "not_implemented"
	CodeUnavailable          Code = "unavailable"
	CodeInternal             Code = "internal"
)

// Error is the API error. Message and Details are safe for the client;
// Cause is kept only for trace logging.
type Error struct {
	Code    Code
	Message string
	Details map[string]any
	Op      string
	Cause   error
}

func (e *Error) Error() string {
	if e.Op != "" {
		return fmt.Sprintf("%s: %s: %s", e.Op, e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

// Is allows comparing by code with errors.Is.
func (e *Error) Is(target error) bool {
	var other *Error
	if !errors.As(target, &other) {
		return false
	}
	return e.Code == other.Code
}

// New creates an error with a code and a message safe for the client.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Newf is the formatted variant.
func Newf(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Wrap attaches the internal cause, which is never serialized.
func (e *Error) Wrap(cause error) *Error {
	e.Cause = cause
	return e
}

// WithOp annotates the operation to ease diagnosis in the logs.
func (e *Error) WithOp(op string) *Error {
	e.Op = op
	return e
}

// WithDetail adds a detail safe for the client.
func (e *Error) WithDetail(key string, value any) *Error {
	if e.Details == nil {
		e.Details = make(map[string]any, 1)
	}
	e.Details[key] = value
	return e
}

// Common constructors.

func InvalidArgument(message string) *Error {
	return New(CodeInvalidArgument, message)
}

func NotFound(message string) *Error {
	return New(CodeNotFound, message)
}

func Conflict(message string) *Error {
	return New(CodeConflict, message)
}

func FailedPrecondition(message string) *Error {
	return New(CodeFailedPrecondition, message)
}

func NotImplemented(message string) *Error {
	return New(CodeNotImplemented, message)
}

func ResourceExhausted(message string) *Error {
	return New(CodeResourceExhausted, message)
}

func Unavailable(message string) *Error {
	return New(CodeUnavailable, message)
}

func Internal() *Error {
	// Deliberately generic message: internal detail is not leaked.
	return New(CodeInternal, "internal service error")
}

// HTTPStatus translates the error code to an HTTP status.
func HTTPStatus(code Code) int {
	switch code {
	case CodeInvalidArgument:
		return http.StatusBadRequest
	case CodeUnauthenticated:
		return http.StatusUnauthorized
	case CodePermissionDenied:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeMethodNotAllowed:
		return http.StatusMethodNotAllowed
	case CodeConflict:
		return http.StatusConflict
	case CodeCanceled:
		return http.StatusRequestTimeout
	case CodeDeadlineExceeded:
		return http.StatusGatewayTimeout
	case CodeUnsupportedMediaType:
		return http.StatusUnsupportedMediaType
	case CodeResourceExhausted:
		return http.StatusRequestEntityTooLarge
	case CodeFailedPrecondition:
		return http.StatusConflict
	case CodeNotImplemented:
		return http.StatusNotImplemented
	case CodeUnavailable:
		return http.StatusServiceUnavailable
	case CodeInternal:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}

// From converts any error into *Error. Errors that are already *Error are
// returned as-is; the rest are considered internal.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return Internal().Wrap(err)
}
