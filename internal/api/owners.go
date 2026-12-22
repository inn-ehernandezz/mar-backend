package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/ids"
	"mar-backend/internal/platform/logging"
	"mar-backend/internal/storage"
)

func ownerProxy(base string) gin.HandlerFunc {
	return upstreamProxy(base, "", func(error) *apierr.Error {
		return apierr.Unavailable("the owner service is unavailable")
	})
}

func upstreamProxy(base, path string, mapError func(error) *apierr.Error) gin.HandlerFunc {
	target, err := url.Parse(base)
	if err != nil {
		panic("invalid owner base URL")
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(req *httputil.ProxyRequest) {
			if path != "" {
				req.Out.URL.Path, req.Out.URL.RawPath = path, ""
			}
			req.SetURL(target)
			req.Out.Header = make(http.Header)
			for _, name := range []string{"Content-Type", "Idempotency-Key", "Accept-Encoding"} {
				if value := req.In.Header.Get(name); value != "" {
					req.Out.Header.Set(name, value)
				}
			}
			req.Out.Header.Set("X-Tenant-ID", logging.TenantID(req.In.Context()))
			req.Out.Header.Set(HeaderRequestID, logging.RequestID(req.In.Context()))
		},
		ModifyResponse: func(response *http.Response) error {
			// The outer middleware already set the same correlation header.
			response.Header.Del(HeaderRequestID)
			return nil
		},
		ErrorLog: log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				err = r.Context().Err()
			}
			problem := mapError(err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(apierr.HTTPStatus(problem.Code))
			_ = json.NewEncoder(w).Encode(ErrorResponse{
				Code: string(problem.Code), Message: problem.Message, RequestID: logging.RequestID(r.Context()),
			})
		},
	}
	return func(c *gin.Context) { proxy.ServeHTTP(c.Writer, c.Request) }
}

var ownerTenancy = config.TenancyConfig{Header: "X-Tenant-ID", RequireHeader: true}

// NewResourceRouter serves the catalog, upload and original-owner contract.
func NewResourceRouter(deps RouterDeps) http.Handler {
	router := newServiceRouter(deps.Config, deps.Logger, deps.Health)
	deps.resourceRoutes(router.Group("/v1", TenantMiddleware(ownerTenancy)), "")
	group := router.Group(ingestion.ResourcePrefix, TenantMiddleware(ownerTenancy), ownerID)
	group.GET("/:id", func(c *gin.Context) {
		ctx := c.Request.Context()
		resource, err := deps.Ingestion.Resources.Get(ctx, logging.TenantID(ctx), c.Param("id"))
		ownerResult(c, resource, err)
	})
	group.GET("/:id/original", func(c *gin.Context) {
		ctx := c.Request.Context()
		original, err := deps.Ingestion.OpenOriginal(ctx, logging.TenantID(ctx), c.Param("id"))
		if err != nil {
			ownerResult(c, nil, err)
			return
		}
		defer original.Body.Close()
		c.DataFromReader(http.StatusOK, original.Info.Size, original.Info.ContentType, original.Body, nil)
	})
	group.PUT("/:id/index", func(c *gin.Context) {
		var input ingestion.IndexPublication
		if err := decodeDocumentRequest(c, &input); err != nil {
			ownerResult(c, nil, storage.ErrInvalidArgument)
			return
		}
		ctx := c.Request.Context()
		resource, err := deps.Ingestion.PublishVersion(ctx, logging.TenantID(ctx), c.Param("id"), input)
		ownerResult(c, resource, err)
	})
	return router
}

// NewJobsRouter serves job state and conditional worker operations.
func NewJobsRouter(deps RouterDeps) http.Handler {
	router := newServiceRouter(deps.Config, deps.Logger, deps.Health)
	deps.jobRoutes(router.Group("/v1", TenantMiddleware(ownerTenancy)), "")
	group := router.Group(ingestion.JobPrefix, TenantMiddleware(ownerTenancy))
	group.POST("", func(c *gin.Context) {
		ctx := c.Request.Context()
		var input storage.JobSubmission
		if err := decodeDocumentRequest(c, &input); err != nil || input.TenantID != logging.TenantID(ctx) {
			ownerResult(c, nil, storage.ErrInvalidArgument)
			return
		}
		job, err := deps.JobService.Submit(ctx, input)
		ownerResult(c, job, err)
	})
	group.Use(ownerID)
	group.GET("/:id", func(c *gin.Context) {
		ctx := c.Request.Context()
		job, err := deps.JobService.Get(ctx, logging.TenantID(ctx), c.Param("id"))
		ownerResult(c, job, err)
	})
	group.PUT("/:id", func(c *gin.Context) {
		ctx := c.Request.Context()
		var input ingestion.JobUpdate
		if err := decodeDocumentRequest(c, &input); err != nil || input.Job.TenantID != logging.TenantID(ctx) ||
			input.Job.JobID != c.Param("id") {
			ownerResult(c, nil, storage.ErrInvalidArgument)
			return
		}
		job, err := deps.JobService.Update(ctx, input.Job, input.ETag)
		ownerResult(c, job, err)
	})
	group.POST("/:id/retry", func(c *gin.Context) {
		ctx := c.Request.Context()
		var input ingestion.JobRetry
		if err := decodeDocumentRequest(c, &input); err != nil || len(input.Reason) > 128 || input.Reason == "" {
			ownerResult(c, nil, storage.ErrInvalidArgument)
			return
		}
		err := deps.JobService.Retry(ctx, storage.Job{
			TenantID: logging.TenantID(ctx), JobID: c.Param("id"), ETag: input.ETag,
		}, input.Reason)
		ownerResult(c, struct{}{}, err)
	})
	return router
}

func ownerID(c *gin.Context) {
	id := c.Param("id")
	if !ids.Valid(id) {
		ownerResult(c, nil, storage.ErrInvalidArgument)
		return
	}
	for i := range c.Params {
		if c.Params[i].Key == "id" {
			c.Params[i].Value = strings.ToLower(id)
		}
	}
	c.Next()
}

func ownerResult(c *gin.Context, result any, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, result)
	case errors.Is(err, storage.ErrNotFound):
		respondError(c, nil, apierr.NotFound("resource or job not found"))
	case errors.Is(err, storage.ErrConflict), errors.Is(err, storage.ErrInvalidTransition):
		respondError(c, nil, apierr.Conflict("the operation conflicts with current state"))
	case errors.Is(err, storage.ErrInvalidArgument), errors.Is(err, storage.ErrInvalidTenant):
		respondError(c, nil, apierr.InvalidArgument("invalid owner request"))
	default:
		respondError(c, nil, apierr.Unavailable("the owner operation is unavailable"))
	}
}
