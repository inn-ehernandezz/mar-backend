package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestRouter(t *testing.T, registry *health.Registry) *gin.Engine {
	t.Helper()

	cfg := config.Config{
		Env:         config.EnvTest,
		ServiceName: "mar",
		Tenancy: config.TenancyConfig{
			Header:        "X-Tenant-ID",
			RequireHeader: true,
		},
	}
	cfg.Server.RequestTimeout = time.Second

	return NewRouter(RouterDeps{Config: cfg, Logger: discardLogger(), Health: registry})
}

func do(t *testing.T, router *gin.Engine, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) ErrorResponse {
	t.Helper()
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not a valid ErrorResponse: %v (%s)", err, rec.Body.String())
	}
	return body
}

func TestLiveIsPublic(t *testing.T) {
	router := newTestRouter(t, health.NewRegistry(time.Second))

	rec := do(t, router, http.MethodGet, "/health/live", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, expected 200", rec.Code)
	}
}

func TestReadyReflectsRegistry(t *testing.T) {
	registry := health.NewRegistry(time.Second)
	router := newTestRouter(t, registry)

	if rec := do(t, router, http.MethodGet, "/health/ready", nil); rec.Code != http.StatusOK {
		t.Fatalf("without checks the status must be 200, got %d", rec.Code)
	}

	registry.Register(health.Check{Name: "qdrant", Fn: func(context.Context) error {
		return errors.New("not available")
	}})

	rec := do(t, router, http.MethodGet, "/health/ready", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("with a failing check the status must be 503, got %d", rec.Code)
	}
}

func TestV1RequiresTenant(t *testing.T) {
	router := newTestRouter(t, health.NewRegistry(time.Second))

	rec := do(t, router, http.MethodPost, "/v1/resources", nil)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, expected 401", rec.Code)
	}
	if got := decodeError(t, rec).Code; got != "unauthenticated" {
		t.Errorf("code = %q, expected unauthenticated", got)
	}
}

func TestQueriesWithoutModels(t *testing.T) {
	router := newTestRouter(t, health.NewRegistry(time.Second))

	rec := do(t, router, http.MethodPost, "/v1/queries", map[string]string{"X-Tenant-ID": "acme"})

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, expected 503", rec.Code)
	}
	if got := decodeError(t, rec).Code; got != "unavailable" {
		t.Errorf("code = %q, expected unavailable", got)
	}
}

func TestUnknownRouteReturnsNotFound(t *testing.T) {
	router := newTestRouter(t, health.NewRegistry(time.Second))

	rec := do(t, router, http.MethodGet, "/no-existe", nil)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, expected 404", rec.Code)
	}
	if got := decodeError(t, rec).Code; got != "not_found" {
		t.Errorf("code = %q, expected not_found", got)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	router := newTestRouter(t, health.NewRegistry(time.Second))

	rec := do(t, router, http.MethodGet, "/v1/search", map[string]string{"X-Tenant-ID": "acme"})

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, expected 405", rec.Code)
	}
	if got := decodeError(t, rec).Code; got != "method_not_allowed" {
		t.Errorf("code = %q, expected method_not_allowed", got)
	}
}

func TestRequestIDIsGeneratedAndEchoed(t *testing.T) {
	router := newTestRouter(t, health.NewRegistry(time.Second))

	rec := do(t, router, http.MethodGet, "/health/live", nil)
	generated := rec.Header().Get(HeaderRequestID)
	if generated == "" {
		t.Fatal("an X-Request-ID was expected in the response")
	}

	rec = do(t, router, http.MethodGet, "/health/live", map[string]string{HeaderRequestID: generated})
	if got := rec.Header().Get(HeaderRequestID); got != generated {
		t.Errorf("X-Request-ID = %q, expected to keep %q", got, generated)
	}
}

func TestRequestIDIgnoresInvalidValue(t *testing.T) {
	router := newTestRouter(t, health.NewRegistry(time.Second))

	rec := do(t, router, http.MethodGet, "/health/live", map[string]string{HeaderRequestID: "no-es-uuid"})

	if got := rec.Header().Get(HeaderRequestID); got == "no-es-uuid" || got == "" {
		t.Errorf("X-Request-ID = %q; a new identifier was expected", got)
	}
}
