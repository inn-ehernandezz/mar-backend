package processing

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"mar-backend/internal/storage"
)

type Result struct {
	ResourceID  string  `json:"resource_id"`
	FileName    string  `json:"file_name"`
	FragmentID  string  `json:"fragment_id"`
	Text        string  `json:"text"`
	Score       float32 `json:"score"`
	Page        int     `json:"page,omitempty"`
	Pages       []int   `json:"pages,omitempty"`
	Section     string  `json:"section,omitempty"`
	Sheet       string  `json:"sheet,omitempty"`
	Cells       string  `json:"cells,omitempty"`
	StartMS     *int64  `json:"start_ms,omitempty"`
	EndMS       *int64  `json:"end_ms,omitempty"`
	ContentType string  `json:"content_type,omitempty"`
}

// ContextSearch expands transcript hits for answer generation.
type ContextSearch struct{ Pipeline *Pipeline }

func (p ContextSearch) Search(ctx context.Context, tenant, query, resourceID string, limit int) ([]Result, error) {
	return p.Pipeline.search(ctx, tenant, query, resourceID, limit, true)
}

func (p *Pipeline) Search(ctx context.Context, tenant, query, resourceID string, limit int) ([]Result, error) {
	return p.search(ctx, tenant, query, resourceID, limit, false)
}

func (p *Pipeline) search(ctx context.Context, tenant, query, resourceID string, limit int, withContext bool) ([]Result, error) {
	vectors, err := p.Embed.Embed(ctx, []string{query})
	if err != nil {
		return nil, failed("embedding_unavailable", err)
	}
	if err = validateVectors(vectors, 1); err != nil {
		return nil, failed("embedding_response_invalid", err)
	}
	written, err := p.searchCollection(ctx, tenant, resourceID, limit, withContext, p.Collection, vectors[0])
	if err != nil || p.VisualCollection == "" {
		return written, err
	}
	visualVector, err := p.embedVisualText(ctx, query)
	if err != nil {
		return nil, failed("visual_embedding_unavailable", err)
	}
	visual, err := p.searchCollection(ctx, tenant, resourceID, limit, false, p.VisualCollection, visualVector)
	if err != nil {
		return nil, err
	}
	return fuseResults(written, visual, limit), nil
}

func (p *Pipeline) searchCollection(ctx context.Context, tenant, resourceID string, limit int, withContext bool, collection string, vector []float32) ([]Result, error) {
	transcripts := make(map[string]transcriptContext)
	// The mandatory tenant isolation filter is injected by the vector store
	// wrapper; this filter only narrows the search by index version and,
	// optionally, by resource.
	filter := &storage.Filter{
		Should: []storage.FieldMatch{
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(documentVersion)},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(csvDocumentVersion)},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(transcriptVersion)},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(imageVersion)},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion("image-v1")},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion("image-v2")},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(videoVersion)},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(previousVideoVersion)},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(visualImageVersion)},
			{Field: storage.FieldIndexVersion, Value: p.indexVersion(visualVideoVersion)},
		},
	}
	if resourceID != "" {
		filter.Must = append(filter.Must, storage.FieldMatch{Field: storage.FieldResourceID, Value: resourceID})
	}
	results := make([]Result, 0, limit)
	resources := make(map[string]storage.Resource)
	const batch = 64
	for offset := uint64(0); ; offset += batch {
		hits, err := p.Vectors.Search(ctx, tenant, collection, storage.SearchQuery{
			VectorName: "dense", Vector: vector, Filter: filter, Limit: batch, Offset: offset, WithPayload: true,
		})
		if err != nil {
			return nil, failed("index_unavailable", err)
		}
		for _, hit := range hits {
			id, _ := hit.Payload[storage.FieldResourceID].(string)
			if id == "" {
				continue
			}
			resource, checked := resources[id]
			if !checked {
				resource, err = p.Resources.Get(ctx, tenant, id)
				if err != nil && !errors.Is(err, storage.ErrNotFound) {
					return nil, failed("resource_unavailable", err)
				}
				resources[id] = resource
			}
			version, _ := hit.Payload[storage.FieldIndexVersion].(string)
			if resource.Status != storage.ResourceProcessed || resource.IndexVersion != version {
				continue
			}
			text, _ := hit.Payload["text"].(string)
			section, _ := hit.Payload[storage.FieldSection].(string)
			sheet, _ := hit.Payload["sheet"].(string)
			cells, _ := hit.Payload["cells"].(string)
			var page int
			switch value := hit.Payload[storage.FieldPageNumber].(type) {
			case int64:
				page = int(value)
			case int:
				page = value
			}
			var pages []int
			if values, ok := hit.Payload["pages"].([]any); ok {
				for _, value := range values {
					if number, ok := value.(int64); ok {
						pages = append(pages, int(number))
					}
				}
			}
			result := Result{ResourceID: id, FileName: resource.FileName, FragmentID: hit.ID,
				Text: text, Score: hit.Score, Page: page, Pages: pages, Section: section, Sheet: sheet, Cells: cells, ContentType: resource.ContentType}
			if version == p.indexVersion(transcriptVersion) || version == p.indexVersion(videoVersion) || version == p.indexVersion(previousVideoVersion) || version == p.indexVersion(visualVideoVersion) {
				start, startOK := hit.Payload[storage.FieldTimestampStart].(int64)
				end, endOK := hit.Payload[storage.FieldTimestampEnd].(int64)
				if !startOK || !endOK || start < 0 || end <= start {
					continue
				}
				result.StartMS, result.EndMS = &start, &end
				if withContext && section != "Lo que se ve" {
					transcript, cached := transcripts[id]
					if !cached {
						transcript, err = p.loadTranscriptContext(ctx, resource)
						if err != nil {
							return nil, failed("transcript_context_unavailable", err)
						}
						transcripts[id] = transcript
					}
					transcript.expand(&result)
				}
			}
			results = append(results, result)
			if len(results) == limit {
				return results, nil
			}
		}
		if len(hits) < batch {
			return results, nil
		}
	}
}

type transcriptContext struct {
	fragments []Fragment
	indexes   map[string]int
}

func (p *Pipeline) loadTranscriptContext(ctx context.Context, resource storage.Resource) (transcriptContext, error) {
	version := transcriptVersion
	if resource.IndexVersion == p.indexVersion(visualVideoVersion) {
		version = visualVideoVersion
	} else if resource.IndexVersion == p.indexVersion(videoVersion) {
		version = videoVersion
	} else if resource.IndexVersion == p.indexVersion(previousVideoVersion) {
		version = previousVideoVersion
	}
	path := checkpointRoot(resource, version) + "/fragments.json"
	var fragments []Fragment
	found, err := readCheckpoint(ctx, p.Objects, p.DerivedContainer, path, &fragments)
	if err != nil || !found {
		return transcriptContext{}, err
	}
	if err := validateFragments(fragments, true); err != nil {
		return transcriptContext{}, err
	}
	indexes := make(map[string]int, len(fragments))
	for i := range fragments {
		id := storage.DeterministicPointID("document", resource.TenantID, resource.ResourceID, resource.IndexVersion, strconv.Itoa(i))
		indexes[id] = i
	}
	return transcriptContext{fragments: fragments, indexes: indexes}, nil
}

func (t transcriptContext) expand(hit *Result) {
	const contextRunes = 700
	const maxGapMS = 2000
	index, ok := t.indexes[hit.FragmentID]
	if !ok {
		return
	}
	first, last := index, index
	size := utf8.RuneCountInString(t.fragments[index].Text)
	for range 2 {
		if first > 0 {
			neighbor := t.fragments[first-1]
			added := 1 + utf8.RuneCountInString(neighbor.Text)
			if neighbor.Section == hit.Section && *t.fragments[first].StartMS-*neighbor.EndMS <= maxGapMS && size+added <= contextRunes {
				first--
				size += added
			}
		}
		if last+1 < len(t.fragments) {
			neighbor := t.fragments[last+1]
			added := 1 + utf8.RuneCountInString(neighbor.Text)
			if neighbor.Section == hit.Section && *neighbor.StartMS-*t.fragments[last].EndMS <= maxGapMS && size+added <= contextRunes {
				last++
				size += added
			}
		}
	}
	text := make([]string, 0, last-first+1)
	start, end := *hit.StartMS, *hit.EndMS
	for _, fragment := range t.fragments[first : last+1] {
		text = append(text, fragment.Text)
		start, end = min(start, *fragment.StartMS), max(end, *fragment.EndMS)
	}
	hit.Text, hit.StartMS, hit.EndMS = strings.Join(text, " "), &start, &end
}
