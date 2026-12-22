package api

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/processing"
	"mar-backend/internal/rag"
)

// RouterDeps groups the dependencies needed to build the router.
type RouterDeps struct {
	Config       config.Config
	Logger       *slog.Logger
	Health       *health.Registry
	Ingestion    *ingestion.Service
	Processing   *processing.Pipeline
	Queries      *rag.Service
	JobService   *ingestion.JobService
	ResourcesURL string
	JobsURL      string
	RAGURL       string
}

// NewRouter builds the HTTP router with the cross-cutting middleware and the
// API routes.
func NewRouter(deps RouterDeps) *gin.Engine {
	router := newServiceRouter(deps.Config, deps.Logger, deps.Health)

	// The /v1 group requires identifying the tenant: it is a cross-cutting
	// requirement of all business operations.
	v1 := router.Group("/v1", TenantMiddleware(deps.Config.Tenancy))
	deps.resourceRoutes(v1, deps.ResourcesURL)
	deps.jobRoutes(v1, deps.JobsURL)
	v1.POST("/search", deps.searchDocuments)
	if deps.RAGURL == "" {
		v1.POST("/queries", deps.queryDocuments)
	} else {
		v1.POST("/queries", upstreamProxy(deps.RAGURL, ragQueryPath, queryError))
	}

	router.NoRoute(noRouteHandler(deps.Logger))
	router.NoMethod(noMethodHandler())

	return router
}

func newServiceRouter(cfg config.Config, logger *slog.Logger, checks *health.Registry) *gin.Engine {
	if cfg.Env != config.EnvDevelopment {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()
	router.RedirectTrailingSlash = false
	router.HandleMethodNotAllowed = true

	router.Use(
		RequestIDMiddleware(),
		RecoveryMiddleware(logger),
		AccessLogMiddleware(logger),
		TimeoutMiddleware(cfg.Server.RequestTimeout),
	)

	router.GET("/health/live", liveHandler())
	router.GET("/health/ready", readyHandler(checks))

	return router
}

func (deps RouterDeps) resourceRoutes(group *gin.RouterGroup, owner string) {
	if owner != "" {
		proxy := ownerProxy(owner)
		group.POST("/resources", proxy)
		group.GET("/resources/:id", proxy)
		group.POST("/resources/:id/index", proxy)
		return
	}
	group.POST("/resources", deps.upload)
	group.GET("/resources/:id", deps.getResource)
	group.POST("/resources/:id/index", deps.indexResource)
}

func (deps RouterDeps) jobRoutes(group *gin.RouterGroup, owner string) {
	if owner != "" {
		proxy := ownerProxy(owner)
		group.GET("/jobs/:id", proxy)
		group.POST("/jobs/:id/cancel", proxy)
		return
	}
	group.GET("/jobs/:id", deps.getJob)
	group.POST("/jobs/:id/cancel", deps.cancelJob)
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
