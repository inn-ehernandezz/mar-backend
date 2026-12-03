package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/ids"
	"mar-backend/internal/platform/logging"
)

func (deps RouterDeps) indexResource(c *gin.Context) {
	if deps.Ingestion == nil || !deps.Ingestion.ProcessingEnabled {
		respondError(c, deps.Logger, apierr.Unavailable("document processing is disabled"))
		return
	}
	id := c.Param("id")
	if !ids.Valid(id) {
		respondError(c, deps.Logger, apierr.InvalidArgument("id must be a UUID"))
		return
	}
	key, valid := requestKey(c, deps)
	if !valid {
		return
	}
	ctx := c.Request.Context()
	c.Header("Idempotency-Key", key)
	job, err := deps.Ingestion.Index(ctx, logging.TenantID(ctx), strings.ToLower(id), key, logging.RequestID(ctx))
	if err != nil {
		deps.ingestionError(c, err)
		return
	}
	c.Header("Location", "/v1/jobs/"+job.JobID)
	c.JSON(http.StatusAccepted, gin.H{"resource_id": job.ResourceID, "job_id": job.JobID, "status": job.Status})
}

func (deps RouterDeps) searchDocuments(c *gin.Context) {
	if deps.Ingestion == nil || deps.Ingestion.Processing == nil {
		respondError(c, deps.Logger, apierr.Unavailable("document search is disabled"))
		return
	}
	var request struct {
		Query      string `json:"query"`
		Limit      *int   `json:"limit"`
		ResourceID string `json:"resource_id"`
	}
	err := decodeDocumentRequest(c, &request)
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			respondError(c, deps.Logger, apierr.ResourceExhausted("the search request exceeds the limit"))
		} else {
			respondError(c, deps.Logger, apierr.InvalidArgument("a valid search JSON object is required"))
		}
		return
	}
	query := strings.TrimSpace(request.Query)
	limit := 10
	if request.Limit != nil {
		limit = *request.Limit
	}
	if query == "" || utf8.RuneCountInString(query) > 1000 || limit < 1 || limit > 50 ||
		(request.ResourceID != "" && !ids.Valid(request.ResourceID)) {
		respondError(c, deps.Logger, apierr.InvalidArgument("query accepts between 1 and 1000 characters, limit between 1 and 50, and resource_id must be a UUID"))
		return
	}
	ctx := c.Request.Context()
	results, err := deps.Ingestion.Processing.Search(ctx, logging.TenantID(ctx), query, strings.ToLower(request.ResourceID), limit)
	if err != nil {
		respondError(c, deps.Logger, apierr.Unavailable("document search is unavailable").Wrap(err))
		return
	}
	c.JSON(http.StatusOK, gin.H{"results": results})
}

func decodeDocumentRequest(c *gin.Context, target any) error {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra json.RawMessage
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("multiple JSON values")
	}
	return err
}
