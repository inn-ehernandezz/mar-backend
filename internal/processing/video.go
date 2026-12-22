package processing

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"mar-backend/internal/storage"
)

func (p *Pipeline) InspectVideo(ctx context.Context, resource storage.Resource, question, target string) ([]Fragment, error) {
	extractor, ok := p.Extract.(HTTPExtractor)
	if !ok {
		return nil, errors.New("the visual analyzer is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	blob, err := storage.OpenOriginal(ctx, p.Originals, p.Objects, p.RawContainer, resource)
	if err != nil {
		return nil, err
	}
	defer blob.Body.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cmp.Or(extractor.VideoURL, extractor.URL), "/")+"/inspect-video", blob.Body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = resource.FileSize
	req.Header.Set("Content-Type", resource.ContentType)
	req.Header.Set("X-Content-SHA256", resource.ContentHash)
	req.Header.Set("X-Image-Question", base64.StdEncoding.EncodeToString([]byte(question)))
	req.Header.Set("X-Video-Time", target)
	var out struct {
		Fragments []Fragment `json:"fragments"`
	}
	if err := requestJSON(extractor.Client.Do, req, 32<<10, &out); err != nil {
		return nil, err
	}
	if len(out.Fragments) > 0 {
		return out.Fragments, validateFragments(out.Fragments, true)
	}
	return nil, nil
}
