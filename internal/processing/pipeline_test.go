package processing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"mar-backend/internal/storage"
)

func TestPipelineResumesAfterDependencyFailures(t *testing.T) {
	ctx := context.Background()
	resource := storage.Resource{
		TenantID: "demo", ResourceID: "resource", FileName: "sample.pdf",
		BlobPath: "tenants/demo/resource/original", ContentHash: "hash",
		ContentType: "application/pdf", Status: storage.ResourceStored,
	}
	objects := &testObjects{blobs: map[string][]byte{"raw/" + resource.BlobPath: []byte("original")}}
	repo := &testResources{resource: resource}
	embed := &testEmbedder{failCall: 2}
	extractor := &testExtractor{}
	index := &testIndex{points: make(map[string]storage.VectorPoint)}
	pipeline := &Pipeline{
		Objects: objects, Resources: repo, Vectors: index, Extract: extractor, Embed: embed,
		RawContainer: "raw", DerivedContainer: "derived", Collection: "test", ModelRevision: "test-revision",
	}
	stage := func(string, int32) error { return nil }
	assertFailure(t, pipeline.Run(ctx, resource, stage), "embedding_unavailable")
	if extractor.calls != 1 || embed.calls != 2 || len(index.points) != batchSize {
		t.Fatalf("extraction calls %d, embedding calls %d, points %d", extractor.calls, embed.calls, len(index.points))
	}
	if hits, err := pipeline.Search(ctx, "demo", "relevant", "", 10); err != nil || len(hits) != 0 {
		t.Fatalf("partial index visible: %v, %v", hits, err)
	}
	before := embed.calls
	index.failPut = true
	assertFailure(t, pipeline.Run(ctx, resource, stage), "index_unavailable")
	if extractor.calls != 1 || embed.calls != before {
		t.Fatalf("index outage repeated durable computation: extract=%d embed=%d", extractor.calls, embed.calls)
	}
	index.failPut = false
	if err := pipeline.Run(ctx, resource, stage); err != nil {
		t.Fatal(err)
	}
	if extractor.calls != 1 || embed.calls != before+1 || len(index.points) != batchSize+1 {
		t.Fatalf("resume recomputed or duplicated data: extract=%d embed=%d points=%d", extractor.calls, embed.calls, len(index.points))
	}
	if repo.resource.Status != storage.ResourceProcessed {
		t.Fatal("resource not published")
	}
	if hits, err := pipeline.Search(ctx, "demo", "relevant", resource.ResourceID, 20); err != nil || len(hits) != batchSize+1 || hits[0].Page != 2 {
		t.Fatalf("published search: %v, %v", hits, err)
	}
	if hits, err := pipeline.Search(ctx, "other-tenant", "relevant", "", 20); err != nil || len(hits) != 0 {
		t.Fatalf("tenant leak: %v, %v", hits, err)
	}
}

func TestCancelledBeforePublishingRemainsInvisible(t *testing.T) {
	ctx := context.Background()
	resource := storage.Resource{
		TenantID: "demo", ResourceID: "resource", BlobPath: "one/original",
		ContentHash: "hash", Status: storage.ResourceStored,
	}
	repo := &testResources{resource: resource}
	pipeline := &Pipeline{
		Objects:   &testObjects{blobs: map[string][]byte{"raw/one/original": []byte("test")}},
		Resources: repo, Vectors: &testIndex{points: make(map[string]storage.VectorPoint)},
		Extract: &testExtractor{}, Embed: &testEmbedder{},
		RawContainer: "raw", DerivedContainer: "derived", Collection: "test", ModelRevision: "test-revision",
	}
	err := pipeline.Run(ctx, resource, func(stage string, _ int32) error {
		if stage == "publishing" {
			return context.Canceled
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || repo.resource.Status != storage.ResourceStored {
		t.Fatalf("cancelled run published a resource: %v, %v", repo.resource.Status, err)
	}
	if hits, err := pipeline.Search(ctx, "demo", "test", "", 10); err != nil || len(hits) != 0 {
		t.Fatalf("cancelled document visible: %v, %v", hits, err)
	}
}

func TestTranscriptRetainsZeroOffsetOnRetry(t *testing.T) {
	ctx := t.Context()
	resource := storage.Resource{
		TenantID: "demo", ResourceID: "recording", FileName: "recording.mp4",
		BlobPath: "recording/original", ContentHash: "hash",
		ContentType: "video/mp4", Status: storage.ResourceStored,
	}
	start, end, continuationEnd := int64(0), int64(1375), int64(2750)
	silenceEnd, laterEnd := int64(8000), int64(9000)
	extractCalls := 0
	extract := extractorFunc(func(context.Context, storage.Resource, io.Reader) ([]Fragment, error) {
		extractCalls++
		return []Fragment{
			{Text: "first words", StartMS: &start, EndMS: &end},
			{Text: "finish the thought", StartMS: &end, EndMS: &continuationEnd},
			{Text: "later words", StartMS: &silenceEnd, EndMS: &laterEnd},
		}, nil
	})
	index := &testIndex{points: make(map[string]storage.VectorPoint), failPut: true}
	pipeline := &Pipeline{
		Objects:   &testObjects{blobs: map[string][]byte{"raw/" + resource.BlobPath: []byte("original")}},
		Resources: &testResources{resource: resource}, Vectors: index, Extract: extract, Embed: &testEmbedder{},
		RawContainer: "raw", DerivedContainer: "derived", Collection: "test", ModelRevision: "test-revision",
	}
	stage := func(string, int32) error { return nil }
	assertFailure(t, pipeline.Run(ctx, resource, stage), "index_unavailable")
	index.failPut = false
	for range 2 {
		if err := pipeline.Run(ctx, resource, stage); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := pipeline.Search(ctx, resource.TenantID, "words", resource.ResourceID, 10)
	if err != nil || len(hits) != 3 || len(index.points) != 3 || extractCalls != 1 {
		t.Fatalf("resume must reuse the transcript without duplicating search hits: hits=%v extract=%d err=%v", hits, extractCalls, err)
	}
	for _, hit := range hits {
		if hit.Text == "first words" && (*hit.StartMS != start || *hit.EndMS != end) {
			t.Fatalf("search changed the indexed fragment interval: %+v", hit)
		}
	}

	contextual := ContextSearch{Pipeline: pipeline}
	hits, err = contextual.Search(ctx, resource.TenantID, "words", resource.ResourceID, 10)
	if err != nil || len(hits) != 3 {
		t.Fatalf("transcript context: %v, %v", hits, err)
	}
	combined := 0
	for _, hit := range hits {
		switch hit.Text {
		case "first words finish the thought":
			combined++
			if *hit.StartMS != start || *hit.EndMS != continuationEnd {
				t.Fatalf("context lost the original interval: %+v", hit)
			}
		case "later words":
			if *hit.StartMS != silenceEnd || *hit.EndMS != laterEnd {
				t.Fatalf("context crossed a silence: %+v", hit)
			}
		default:
			t.Fatalf("unexpected contextual hit: %+v", hit)
		}
	}
	if combined != 2 {
		t.Fatalf("expected context for both neighboring fragments, found %d", combined)
	}
}

type extractorFunc func(context.Context, storage.Resource, io.Reader) ([]Fragment, error)

func (f extractorFunc) Extract(ctx context.Context, resource storage.Resource, body io.Reader) ([]Fragment, error) {
	return f(ctx, resource, body)
}

func assertFailure(t *testing.T, err error, code string) {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

type testObjects struct {
	storage.ObjectStore
	blobs map[string][]byte
}

func (s *testObjects) Get(_ context.Context, container, key string) (storage.ObjectReader, error) {
	data, ok := s.blobs[container+"/"+key]
	if !ok {
		return storage.ObjectReader{}, storage.ErrNotFound
	}
	return storage.ObjectReader{Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func (s *testObjects) Put(_ context.Context, in storage.PutObjectInput) (storage.ObjectInfo, error) {
	key := in.Container + "/" + in.Name
	if _, exists := s.blobs[key]; exists && in.IfNoneMatch {
		return storage.ObjectInfo{}, storage.ErrPreconditionFailed
	}
	data, err := io.ReadAll(in.Body)
	if err == nil {
		s.blobs[key] = data
	}
	return storage.ObjectInfo{}, err
}

type testResources struct {
	storage.ResourceRepository
	resource storage.Resource
}

func (r *testResources) Get(_ context.Context, tenant, id string) (storage.Resource, error) {
	if r.resource.TenantID != tenant || r.resource.ResourceID != id {
		return storage.Resource{}, storage.ErrNotFound
	}
	return r.resource, nil
}

func (r *testResources) Update(_ context.Context, resource storage.Resource, _ string) (storage.Resource, error) {
	r.resource = resource
	return resource, nil
}

type testExtractor struct{ calls int }

func (e *testExtractor) Extract(context.Context, storage.Resource, io.Reader) ([]Fragment, error) {
	e.calls++
	out := make([]Fragment, batchSize+1)
	for i := range out {
		out[i] = Fragment{Text: fmt.Sprint("fragment ", i), Page: 2}
	}
	return out, nil
}

type testEmbedder struct{ calls, failCall int }

func (e *testEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	e.calls++
	if e.calls == e.failCall {
		return nil, errors.New("model temporarily unavailable")
	}
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = make([]float32, vectorSize)
		out[i][0] = 1
	}
	return out, nil
}

type testIndex struct {
	storage.TenantVectorStore
	points  map[string]storage.VectorPoint
	failPut bool
}

func (q *testIndex) Upsert(_ context.Context, _, _ string, points []storage.VectorPoint) error {
	if q.failPut {
		return errors.New("Qdrant unavailable")
	}
	for _, point := range points {
		q.points[point.ID] = point
	}
	return nil
}

func (q *testIndex) Search(_ context.Context, tenant, _ string, query storage.SearchQuery) ([]storage.ScoredPoint, error) {
	var out []storage.ScoredPoint
	for _, point := range q.points {
		// The tenant-isolated port guarantees the tenant condition; the fake
		// mirrors it so the cross-tenant assertions stay meaningful.
		if point.Payload[storage.FieldTenantID] != tenant {
			continue
		}
		matches := true
		for _, match := range query.Filter.Must {
			matches = matches && point.Payload[match.Field] == match.Value
		}
		shouldMatch := len(query.Filter.Should) == 0
		for _, match := range query.Filter.Should {
			shouldMatch = shouldMatch || point.Payload[match.Field] == match.Value
		}
		if matches && shouldMatch {
			out = append(out, storage.ScoredPoint{ID: point.ID, Payload: point.Payload, Score: 1})
		}
	}
	return out, nil
}

func TestReindexUsesNewTranscriptAndKeepsLegacySearchUntilPublish(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		contentType, legacy, current string
		vision                       bool
	}{
		{"audio/ogg", "transcript-v1", transcriptVersion, false},
		{"video/mp4", "video-v2", videoVersion, true},
	} {
		t.Run(tc.contentType, func(t *testing.T) {
			resource := storage.Resource{
				TenantID: "demo", ResourceID: "recording", BlobPath: "recording/original",
				ContentType: tc.contentType, ContentHash: "hash", Status: storage.ResourceProcessed,
				IndexVersion: tc.legacy + ":test-revision",
			}
			objects := &testObjects{blobs: map[string][]byte{
				"raw/" + resource.BlobPath: []byte("original audio"),
				"derived/" + checkpointRoot(resource, tc.legacy) + "/fragments.json": []byte(
					`[{"text":"old first","start_ms":0,"end_ms":1000},{"text":"old second","start_ms":1000,"end_ms":2000}]`,
				),
			}}
			id := storage.DeterministicPointID("document", resource.TenantID, resource.ResourceID, resource.IndexVersion, "0")
			index := &testIndex{points: map[string]storage.VectorPoint{id: {
				ID: id,
				Payload: map[string]any{
					storage.FieldTenantID: resource.TenantID, storage.FieldResourceID: resource.ResourceID,
					storage.FieldIndexVersion: resource.IndexVersion, "text": "old first",
					storage.FieldTimestampStart: int64(0), storage.FieldTimestampEnd: int64(1000),
				},
			}}}
			start, end := int64(100), int64(900)
			extractCalls := 0
			repo := &testResources{resource: resource}
			pipeline := &Pipeline{
				VideoVision: tc.vision, Objects: objects, Resources: repo,
				Vectors: index, Embed: &testEmbedder{}, RawContainer: "raw", DerivedContainer: "derived",
				Collection: "test", ModelRevision: "test-revision",
				Extract: extractorFunc(func(_ context.Context, _ storage.Resource, body io.Reader) ([]Fragment, error) {
					extractCalls++
					original, err := io.ReadAll(body)
					if err != nil || string(original) != "original audio" {
						t.Fatalf("unexpected extraction input %q, error %v", original, err)
					}
					return []Fragment{{Text: "updated transcription", StartMS: &start, EndMS: &end}}, nil
				}),
			}
			search := ContextSearch{Pipeline: pipeline}
			hits, err := search.Search(ctx, resource.TenantID, "words", resource.ResourceID, 10)
			if err != nil || len(hits) != 1 || hits[0].Text != "old first old second" || *hits[0].EndMS != 2000 {
				t.Fatalf("legacy transcript context: %v, %v", hits, err)
			}
			job := storage.Job{TenantID: resource.TenantID, ResourceID: resource.ResourceID, JobID: "job", Attempts: 1, CreatedAt: time.Unix(1, 0)}
			if err := pipeline.Prepare(ctx, resource, func(string, int32) error { return nil }); err != nil {
				t.Fatal(err)
			}
			allowed := func(context.Context) error { return nil }
			index.failPut = true
			assertFailure(t, pipeline.StageIndex(ctx, job, resource), "index_unavailable")
			assertFailure(t, pipeline.PublishIndex(ctx, job, resource, allowed), "index_receipt_missing")
			hits, err = search.Search(ctx, resource.TenantID, "words", resource.ResourceID, 10)
			if err != nil || len(hits) != 1 || hits[0].Text != "old first old second" {
				t.Fatalf("failed reindex hid legacy evidence: %v, %v", hits, err)
			}
			index.failPut = false
			if err := pipeline.StageIndex(ctx, job, resource); err != nil {
				t.Fatal(err)
			}
			if err := pipeline.PublishIndex(ctx, job, resource, func(context.Context) error { return context.Canceled }); !errors.Is(err, context.Canceled) {
				t.Fatalf("unauthorized publication: %v", err)
			}
			hits, err = search.Search(ctx, resource.TenantID, "words", resource.ResourceID, 10)
			if err != nil || len(hits) != 1 || hits[0].Text != "old first old second" {
				t.Fatalf("staged reindex became visible before publication: %v, %v", hits, err)
			}
			if err := pipeline.PublishIndex(ctx, job, resource, allowed); err != nil {
				t.Fatal(err)
			}
			assertFailure(t, pipeline.publish(ctx, resource, resource.IndexVersion, "", nil), "index_publication_superseded")
			hits, err = search.Search(ctx, resource.TenantID, "words", resource.ResourceID, 10)
			if err != nil || extractCalls != 1 || len(hits) != 1 || hits[0].Text != "updated transcription" ||
				*hits[0].StartMS != start || *hits[0].EndMS != end ||
				repo.resource.IndexVersion != pipeline.indexVersion(tc.current) {
				t.Fatalf("updated transcript not published correctly: %v, extract calls %d, error %v", hits, extractCalls, err)
			}
		})
	}
}
