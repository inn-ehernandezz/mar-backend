package storage

import (
	"context"
	"errors"
	"testing"
)

// fakeVectorStore is a raw VectorStore that records what the wrapper passes
// down, so the mandatory tenant conditions can be asserted without Qdrant.
type fakeVectorStore struct {
	points map[string]VectorPoint

	lastSearch SearchQuery
	lastScroll ScrollQuery
	lastCount  *Filter
	lastDelete *Filter
	lastUpsert []VectorPoint
	deletedIDs []string
}

func newFakeVectorStore(points ...VectorPoint) *fakeVectorStore {
	f := &fakeVectorStore{points: map[string]VectorPoint{}}
	for _, point := range points {
		f.points[point.ID] = point
	}
	return f
}

func (f *fakeVectorStore) Ping(context.Context) error { return nil }
func (f *fakeVectorStore) Close() error               { return nil }
func (f *fakeVectorStore) EnsureCollection(context.Context, CollectionSpec) (CollectionInfo, error) {
	return CollectionInfo{}, nil
}

func (f *fakeVectorStore) Upsert(_ context.Context, _ string, points []VectorPoint) error {
	f.lastUpsert = points
	for _, point := range points {
		f.points[point.ID] = point
	}
	return nil
}

func (f *fakeVectorStore) Get(_ context.Context, _ string, ids []string) ([]VectorPoint, error) {
	out := make([]VectorPoint, 0, len(ids))
	for _, id := range ids {
		if point, ok := f.points[id]; ok {
			out = append(out, point)
		}
	}
	return out, nil
}

func (f *fakeVectorStore) Search(_ context.Context, _ string, query SearchQuery) ([]ScoredPoint, error) {
	f.lastSearch = query
	return nil, nil
}

func (f *fakeVectorStore) DeleteByIDs(_ context.Context, _ string, ids []string) error {
	f.deletedIDs = append(f.deletedIDs, ids...)
	for _, id := range ids {
		delete(f.points, id)
	}
	return nil
}

func (f *fakeVectorStore) DeleteByFilter(_ context.Context, _ string, filter Filter) (uint64, error) {
	f.lastDelete = &filter
	return 1, nil
}

func (f *fakeVectorStore) Scroll(_ context.Context, _ string, query ScrollQuery) (ScrollResult, error) {
	f.lastScroll = query
	return ScrollResult{}, nil
}

func (f *fakeVectorStore) Count(_ context.Context, _ string, filter *Filter) (uint64, error) {
	f.lastCount = filter
	return 0, nil
}

// mandatoryTenant returns the tenant value forced into a filter and fails the
// test if there is none or more than one.
func mandatoryTenant(t *testing.T, filter *Filter) string {
	t.Helper()
	if filter == nil {
		t.Fatal("the wrapper did not build a filter")
	}
	var found []string
	for _, match := range filter.Must {
		if match.Field == FieldTenantID {
			found = append(found, match.Value)
		}
	}
	if len(found) != 1 {
		t.Fatalf("expected exactly one mandatory tenant condition, got %v", filter.Must)
	}
	return found[0]
}

func TestTenantStoreRejectsInvalidTenant(t *testing.T) {
	ctx := context.Background()
	store := NewTenantStore(newFakeVectorStore())

	for _, tenant := range []string{"", "   ", "bad tenant", string(make([]byte, maxTenantLen+1))} {
		if err := store.Upsert(ctx, tenant, "c", []VectorPoint{{ID: "x"}}); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("Upsert(%q) error = %v; expected ErrInvalidTenant", tenant, err)
		}
		if _, err := store.Search(ctx, tenant, "c", SearchQuery{}); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("Search(%q) error = %v; expected ErrInvalidTenant", tenant, err)
		}
		if _, err := store.Get(ctx, tenant, "c", []string{"x"}); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("Get(%q) error = %v; expected ErrInvalidTenant", tenant, err)
		}
		if err := store.DeleteByIDs(ctx, tenant, "c", []string{"x"}); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("DeleteByIDs(%q) error = %v; expected ErrInvalidTenant", tenant, err)
		}
		if _, err := store.DeleteByFilter(ctx, tenant, "c", Filter{}); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("DeleteByFilter(%q) error = %v; expected ErrInvalidTenant", tenant, err)
		}
		if _, err := store.Scroll(ctx, tenant, "c", ScrollQuery{}); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("Scroll(%q) error = %v; expected ErrInvalidTenant", tenant, err)
		}
		if _, err := store.Count(ctx, tenant, "c", nil); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("Count(%q) error = %v; expected ErrInvalidTenant", tenant, err)
		}
	}
}

func TestTenantStoreInjectsMandatoryTenantFilter(t *testing.T) {
	ctx := context.Background()
	inner := newFakeVectorStore()
	store := NewTenantStore(inner)

	caller := &Filter{
		Must:    []FieldMatch{{Field: FieldTenantID, Value: "victim"}, {Field: FieldResourceID, Value: "res-1"}},
		Should:  []FieldMatch{{Field: FieldTenantID, Value: "victim"}, {Field: FieldContentType, Value: "text/plain"}},
		MustNot: []FieldMatch{{Field: FieldTenantID, Value: "authorized"}},
	}

	if _, err := store.Search(ctx, "authorized", "c", SearchQuery{Filter: caller}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got := mandatoryTenant(t, inner.lastSearch.Filter); got != "authorized" {
		t.Fatalf("mandatory tenant = %q; expected authorized", got)
	}
	// The caller's tenant conditions are dropped from every section, so they
	// can neither override nor contradict the mandatory one.
	assertNoTenantCondition(t, inner.lastSearch.Filter)
	// The unrelated caller conditions are preserved.
	if !containsMatch(inner.lastSearch.Filter.Must, FieldResourceID, "res-1") {
		t.Errorf("caller resource condition was lost: %v", inner.lastSearch.Filter.Must)
	}
	if !containsMatch(inner.lastSearch.Filter.Should, FieldContentType, "text/plain") {
		t.Errorf("caller should condition was lost: %v", inner.lastSearch.Filter.Should)
	}

	if _, err := store.Count(ctx, "authorized", "c", caller); err != nil {
		t.Fatalf("Count: %v", err)
	}
	if got := mandatoryTenant(t, inner.lastCount); got != "authorized" {
		t.Fatalf("Count mandatory tenant = %q; expected authorized", got)
	}
	assertNoTenantCondition(t, inner.lastCount)

	if _, err := store.Scroll(ctx, "authorized", "c", ScrollQuery{Filter: caller}); err != nil {
		t.Fatalf("Scroll: %v", err)
	}
	if got := mandatoryTenant(t, inner.lastScroll.Filter); got != "authorized" {
		t.Fatalf("Scroll mandatory tenant = %q; expected authorized", got)
	}

	if _, err := store.DeleteByFilter(ctx, "authorized", "c", *caller); err != nil {
		t.Fatalf("DeleteByFilter: %v", err)
	}
	if got := mandatoryTenant(t, inner.lastDelete); got != "authorized" {
		t.Fatalf("DeleteByFilter mandatory tenant = %q; expected authorized", got)
	}
	assertNoTenantCondition(t, inner.lastDelete)
}

func TestTenantStoreUpsertRejectsForeignPayload(t *testing.T) {
	ctx := context.Background()
	inner := newFakeVectorStore()
	store := NewTenantStore(inner)

	err := store.Upsert(ctx, "tenant-a", "c", []VectorPoint{
		{ID: "11111111-1111-1111-1111-111111111111", Payload: map[string]any{FieldTenantID: "tenant-b"}},
	})
	if !errors.Is(err, ErrTenantMismatch) {
		t.Fatalf("error = %v; expected ErrTenantMismatch", err)
	}
	if inner.lastUpsert != nil {
		t.Error("the foreign point reached the adapter")
	}
}

func TestTenantStoreUpsertFillsMissingTenant(t *testing.T) {
	ctx := context.Background()
	inner := newFakeVectorStore()
	store := NewTenantStore(inner)

	point := VectorPoint{ID: "22222222-2222-2222-2222-222222222222"}
	if err := store.Upsert(ctx, "tenant-a", "c", []VectorPoint{point}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if inner.lastUpsert[0].Payload[FieldTenantID] != "tenant-a" {
		t.Fatalf("payload tenant = %v; expected tenant-a", inner.lastUpsert[0].Payload[FieldTenantID])
	}
}

func TestTenantStoreUpsertRejectsForeignPointID(t *testing.T) {
	ctx := context.Background()
	id := "33333333-3333-3333-3333-333333333333"
	inner := newFakeVectorStore(VectorPoint{ID: id, Payload: map[string]any{FieldTenantID: "tenant-b"}})
	store := NewTenantStore(inner)

	err := store.Upsert(ctx, "tenant-a", "c", []VectorPoint{
		{ID: id, Payload: map[string]any{FieldTenantID: "tenant-a"}},
	})
	if !errors.Is(err, ErrTenantMismatch) {
		t.Fatalf("error = %v; expected ErrTenantMismatch", err)
	}
	if inner.lastUpsert != nil {
		t.Error("the upsert that would overwrite another tenant's point reached the adapter")
	}
}

func TestTenantStoreGetReturnsOnlyOwnedPoints(t *testing.T) {
	ctx := context.Background()
	inner := newFakeVectorStore(
		VectorPoint{ID: "a1", Payload: map[string]any{FieldTenantID: "tenant-a"}},
		VectorPoint{ID: "b1", Payload: map[string]any{FieldTenantID: "tenant-b"}},
	)
	store := NewTenantStore(inner)

	points, err := store.Get(ctx, "tenant-a", "c", []string{"a1", "b1"})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(points) != 1 || points[0].ID != "a1" {
		t.Fatalf("Get returned %+v; expected only the tenant-a point", points)
	}
}

func TestTenantStoreDeleteByIDsOnlyDeletesOwnedPoints(t *testing.T) {
	ctx := context.Background()
	inner := newFakeVectorStore(
		VectorPoint{ID: "a1", Payload: map[string]any{FieldTenantID: "tenant-a"}},
		VectorPoint{ID: "b1", Payload: map[string]any{FieldTenantID: "tenant-b"}},
	)
	store := NewTenantStore(inner)

	if err := store.DeleteByIDs(ctx, "tenant-a", "c", []string{"a1", "b1"}); err != nil {
		t.Fatalf("DeleteByIDs: %v", err)
	}
	if len(inner.deletedIDs) != 1 || inner.deletedIDs[0] != "a1" {
		t.Fatalf("deleted ids = %v; expected only a1", inner.deletedIDs)
	}
	if _, ok := inner.points["b1"]; !ok {
		t.Error("the other tenant's point was deleted")
	}
}

func assertNoTenantCondition(t *testing.T, filter *Filter) {
	t.Helper()
	for name, matches := range map[string][]FieldMatch{"must": filter.Must, "should": filter.Should, "must_not": filter.MustNot} {
		for _, match := range matches {
			if match.Field == FieldTenantID && match.Value != filterValueOf(filter) {
				t.Errorf("caller tenant condition leaked into %s: %v", name, match)
			}
		}
	}
}

// filterValueOf returns the single mandatory tenant value of a scoped filter.
func filterValueOf(filter *Filter) string {
	for _, match := range filter.Must {
		if match.Field == FieldTenantID {
			return match.Value
		}
	}
	return ""
}

func containsMatch(matches []FieldMatch, field, value string) bool {
	for _, match := range matches {
		if match.Field == field && match.Value == value {
			return true
		}
	}
	return false
}
