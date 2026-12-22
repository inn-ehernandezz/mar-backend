package processing

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

const visualVectorSize = 768
const visualModel = "google/siglip-base-patch16-224"
const visualRevision = "7fd15f0689c79d79e38b1c2e2e2370a7bf2761ed"

func validVisualVector(vector []float32) bool {
	if len(vector) != visualVectorSize {
		return false
	}
	var norm float64
	for _, value := range vector {
		norm += float64(value) * float64(value)
	}
	return norm > 0 && !math.IsInf(norm, 0)
}

func (p *Pipeline) embedVisualText(ctx context.Context, query string) ([]float32, error) {
	extractor, ok := p.Extract.(HTTPExtractor)
	if !ok {
		return nil, errors.New("visual extractor not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cmp.Or(extractor.ImageURL, extractor.URL), "/")+"/embed-visual-text", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var out struct {
		Vector []float32 `json:"vector"`
	}
	if err := requestJSON(extractor.Client.Do, req, 64<<10, &out); err != nil {
		return nil, err
	}
	if !validVisualVector(out.Vector) {
		return nil, errors.New("the model returned an invalid visual vector")
	}
	return out.Vector, nil
}

func fuseResults(written, visual []Result, limit int) []Result {
	if len(visual) == 0 {
		return written
	}
	const rankConstant = 60
	order := make([]Result, 0, len(written)+len(visual))
	indexes := make(map[string]int, cap(order))
	for _, results := range [][]Result{written, visual} {
		for rank, item := range results {
			index, found := indexes[item.FragmentID]
			if !found {
				index = len(order)
				indexes[item.FragmentID] = index
				item.Score = 0
				order = append(order, item)
			}
			order[index].Score += 1 / float32(rankConstant+rank+1)
		}
	}
	slices.SortStableFunc(order, func(a, b Result) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return 0
	})
	return order[:min(limit, len(order))]
}
