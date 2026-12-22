package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/platform/ids"
	"mar-backend/internal/platform/logging"
	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

// NewIndexRouter exposes the private index service on its own listener.
func NewIndexRouter(cfg config.Config, logger *slog.Logger, checks *health.Registry, pipeline *processing.Pipeline, jobs ingestion.JobReader) http.Handler {
	router := newServiceRouter(cfg, logger, checks)
	group := router.Group(processing.IndexPrefix, TenantMiddleware(ownerTenancy))
	group.POST("/search", func(c *gin.Context) {
		var input processing.IndexSearch
		if err := decodeDocumentRequest(c, &input); err != nil {
			respondError(c, nil, apierr.InvalidArgument("invalid search request"))
			return
		}
		input.Query = strings.TrimSpace(input.Query)
		if input.Query == "" || utf8.RuneCountInString(input.Query) > 1000 || input.Limit < 1 || input.Limit > 50 ||
			(input.ResourceID != "" && !ids.Valid(input.ResourceID)) {
			respondError(c, nil, apierr.InvalidArgument("invalid search parameters"))
			return
		}
		ctx := c.Request.Context()
		search := pipeline.Search
		if input.WithContext {
			search = processing.ContextSearch{Pipeline: pipeline}.Search
		}
		results, err := search(ctx, logging.TenantID(ctx), input.Query, strings.ToLower(input.ResourceID), input.Limit)
		if err != nil {
			indexError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"results": results})
	})
	group.POST("/report", func(c *gin.Context) {
		var input processing.IndexReport
		if err := decodeDocumentRequest(c, &input); err != nil || !ids.Valid(input.ResourceID) {
			respondError(c, nil, apierr.InvalidArgument("invalid report resource"))
			return
		}
		ctx := c.Request.Context()
		results, err := pipeline.ReadReportFragments(ctx, logging.TenantID(ctx), strings.ToLower(input.ResourceID))
		if err != nil {
			indexError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"results": results})
	})
	group.POST("/stage", indexCommand(pipeline, jobs, false))
	group.POST("/publish", indexCommand(pipeline, jobs, true))
	return router
}

func indexCommand(pipeline *processing.Pipeline, jobs ingestion.JobReader, publish bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input processing.IndexCommand
		if err := decodeDocumentRequest(c, &input); err != nil || !ids.Valid(input.JobID) || !ids.Valid(input.ResourceID) || input.Attempt < 1 {
			respondError(c, nil, apierr.InvalidArgument("invalid index command"))
			return
		}
		ctx := logging.WithJobID(c.Request.Context(), input.JobID)
		c.Request = c.Request.WithContext(ctx)
		tenant := logging.TenantID(ctx)
		loadAttempt := func(ctx context.Context) (storage.Job, error) {
			job, err := jobs.Get(ctx, tenant, input.JobID)
			if err != nil {
				return storage.Job{}, err
			}
			if job.ResourceID != input.ResourceID || job.Attempts != input.Attempt || job.Status != storage.JobProcessing ||
				job.LeaseUntil == nil || !job.LeaseUntil.After(time.Now()) {
				return storage.Job{}, storage.ErrConflict
			}
			if (publish && (!job.CommitStarted || job.Stage != "publishing")) || (!publish && job.Stage != "embedding") {
				return storage.Job{}, storage.ErrConflict
			}
			return job, nil
		}
		job, err := loadAttempt(ctx)
		if err != nil {
			indexError(c, err)
			return
		}
		resource, err := pipeline.Resources.Get(ctx, tenant, job.ResourceID)
		if err != nil {
			indexError(c, err)
			return
		}
		if publish {
			err = pipeline.PublishIndex(ctx, job, resource, func(ctx context.Context) error {
				_, err := loadAttempt(ctx)
				return err
			})
		} else {
			err = pipeline.StageIndex(ctx, job, resource)
		}
		if err != nil {
			indexError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{})
	}
}

func indexError(c *gin.Context, err error) {
	var failure *processing.Failure
	switch {
	case errors.As(err, &failure):
		status := http.StatusServiceUnavailable
		if failure.Permanent {
			status = http.StatusUnprocessableEntity
		}
		respondStatusError(c, status, apierr.Code(failure.Code), "index operation failed")
	case errors.Is(err, storage.ErrConflict):
		respondError(c, nil, apierr.Conflict("index attempt is no longer authorized"))
	case errors.Is(err, storage.ErrNotFound):
		respondError(c, nil, apierr.NotFound("index target not found"))
	default:
		respondError(c, nil, apierr.Unavailable("the index operation is unavailable"))
	}
}
