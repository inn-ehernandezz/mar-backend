package processing

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"mar-backend/internal/storage"
)

type PhotoObservation struct {
	Answer      string `json:"answer"`
	Observation string `json:"observation"`
}

func (p *Pipeline) InspectPhoto(ctx context.Context, resource storage.Resource, question, region, contextText string) (PhotoObservation, error) {
	extractor, ok := p.Extract.(HTTPExtractor)
	if !ok {
		return PhotoObservation{}, errors.New("the visual analyzer is not configured")
	}
	blob, err := storage.OpenOriginal(ctx, p.Originals, p.Objects, p.RawContainer, resource)
	if err != nil {
		return PhotoObservation{}, err
	}
	defer blob.Body.Close()
	return extractor.inspectPhoto(ctx, resource, blob.Body, question, region, contextText)
}

func (e HTTPExtractor) inspectPhoto(ctx context.Context, resource storage.Resource, body io.Reader, question, region, contextText string) (PhotoObservation, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cmp.Or(e.ImageURL, e.URL), "/")+"/inspect-image", body)
	if err != nil {
		return PhotoObservation{}, err
	}
	req.ContentLength = resource.FileSize
	req.Header.Set("Content-Type", resource.ContentType)
	req.Header.Set("X-Content-SHA256", resource.ContentHash)
	req.Header.Set("X-Image-Question", base64.StdEncoding.EncodeToString([]byte(question)))
	req.Header.Set("X-Image-Region", region)
	req.Header.Set("X-Image-Context", base64.StdEncoding.EncodeToString([]byte(contextText)))
	var out PhotoObservation
	err = requestJSON(e.Client.Do, req, 16<<10, &out)
	return out, err
}
