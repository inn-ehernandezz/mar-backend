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

const ragQueryPath = "/internal/v1/queries"

// NewRAGRouter runs the query handler on the private RAG listener.
func NewRAGRouter(deps RouterDeps) http.Handler {
	router := newServiceRouter(deps.Config, deps.Logger, deps.Health)
	router.POST(ragQueryPath, TenantMiddleware(ownerTenancy), deps.queryDocuments)
	router.NoRoute(noRouteHandler(deps.Logger))
	router.NoMethod(noMethodHandler())
	return router
}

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
	if err != nil {
		respondError(c, deps.Logger, queryError(err))
		return
	}
	c.JSON(http.StatusOK, response)
}

func queryError(err error) *apierr.Error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return apierr.New(apierr.CodeDeadlineExceeded, "the query timed out").Wrap(err)
	case errors.Is(err, context.Canceled):
		return apierr.New(apierr.CodeCanceled, "the query was canceled").Wrap(err)
	default:
		return apierr.Unavailable("the query with sources is unavailable").Wrap(err)
	}
}
