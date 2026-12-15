package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/ids"
	"mar-backend/internal/platform/logging"
)

func (deps RouterDeps) queryDocuments(c *gin.Context) {
	if deps.Queries == nil {
		respondError(c, deps.Logger, apierr.Unavailable("queries with sources are not configured"))
		return
	}
	var request struct {
		Query      string `json:"query"`
		ResourceID string `json:"resource_id"`
	}
	if err := decodeDocumentRequest(c, &request); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			respondError(c, deps.Logger, apierr.ResourceExhausted("the query request exceeds the limit"))
		} else {
			respondError(c, deps.Logger, apierr.InvalidArgument("a valid query JSON object is required"))
		}
		return
	}
	question := strings.TrimSpace(request.Query)
	if question == "" || utf8.RuneCountInString(question) > 1000 || (request.ResourceID != "" && !ids.Valid(request.ResourceID)) {
		respondError(c, deps.Logger, apierr.InvalidArgument("query accepts between 1 and 1000 characters and resource_id must be a UUID"))
		return
	}

	ctx := logging.With(c.Request.Context(), deps.Logger)
	response, err := deps.Queries.Query(ctx, logging.TenantID(ctx), question, strings.ToLower(request.ResourceID))
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		respondError(c, deps.Logger, apierr.New(apierr.CodeDeadlineExceeded, "the query timed out").Wrap(err))
	case errors.Is(err, context.Canceled):
		respondError(c, deps.Logger, apierr.New(apierr.CodeCanceled, "the query was canceled").Wrap(err))
	case err != nil:
		respondError(c, deps.Logger, apierr.Unavailable("the query with sources is unavailable").Wrap(err))
	default:
		c.JSON(http.StatusOK, response)
	}
}
