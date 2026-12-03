package api

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/rag"
)

// RouterDeps groups the dependencies needed to build the router.
type RouterDeps struct {
	Config    config.Config
	Logger    *slog.Logger
	Health    *health.Registry
	Ingestion *ingestion.Service
	Queries   *rag.Service
}

// NewRouter builds the HTTP router with the cross-cutting middleware and the
// API routes.
func NewRouter(deps RouterDeps) *gin.Engine {
	if deps.Config.Env != config.EnvDevelopment {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()
	router.RedirectTrailingSlash = false
	router.HandleMethodNotAllowed = true

	router.Use(
		RequestIDMiddleware(),
		RecoveryMiddleware(deps.Logger),
		AccessLogMiddleware(deps.Logger),
		TimeoutMiddleware(deps.Config.Server.RequestTimeout),
	)

	router.GET("/health/live", liveHandler())
	router.GET("/health/ready", readyHandler(deps.Health))

	// The /v1 group requires identifying the tenant: it is a cross-cutting
	// requirement of all business operations.
	v1 := router.Group("/v1", TenantMiddleware(deps.Config.Tenancy))
	{
		v1.POST("/resources", deps.upload)
		v1.GET("/resources/:id", deps.getResource)
		v1.POST("/resources/:id/index", deps.indexResource)
		v1.GET("/jobs/:id", deps.getJob)
		v1.POST("/jobs/:id/cancel", deps.cancelJob)
		v1.POST("/search", deps.searchDocuments)
		v1.POST("/queries", deps.queryDocuments)
	}

	router.NoRoute(noRouteHandler(deps.Logger))
	router.NoMethod(noMethodHandler())

	return router
}

func liveHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": health.StatusOK})
	}
}

func readyHandler(registry *health.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		if registry == nil {
			c.JSON(http.StatusOK, health.Report{
				Status: health.StatusOK,
				Checks: map[string]health.CheckResult{},
			})
			return
		}

		report := registry.Report(c.Request.Context())
		status := http.StatusOK
		if report.Status != health.StatusOK {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, report)
	}
}

func noRouteHandler(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		respondError(c, logger, apierr.NotFound("resource not found").
			WithOp("router"))
	}
}

func noMethodHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		respondStatusError(c, http.StatusMethodNotAllowed, apierr.CodeMethodNotAllowed,
			"method not allowed for this route")
	}
}
