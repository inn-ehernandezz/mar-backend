package qdrant

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"mar-backend/internal/storage"
)

// newTestStore builds the adapter against the local Qdrant and skips the test
// if the service is not available.
func newTestStore(t *testing.T) *Store {
	t.Helper()

	store, err := New(Config{
		URL:            env("MAR_QDRANT_URL", "http://localhost:6334"),
		RequestTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("create Qdrant adapter: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := store.Ping(ctx); err != nil {
		t.Skipf("Qdrant unavailable (%v); skipping integration test", err)
	}
	return store
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// testCollection creates a collection with a unique name and deletes it at the
// end.
func testCollection(t *testing.T, store *Store, size uint64) string {
	t.Helper()

	name := fmt.Sprintf("mar_it_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_ = store.client.DeleteCollection(context.Background(), name)
	})

	if _, err := store.EnsureCollection(context.Background(), storage.CollectionSpec{
		Name: name,
		Vectors: map[string]storage.VectorParams{
			"dense": {Size: size, Distance: storage.DistanceCosine},
		},
		Indexes: []storage.PayloadIndex{
			{Field: storage.FieldTenantID, Type: storage.IndexKeyword},
			{Field: storage.FieldResourceID, Type: storage.IndexKeyword},
			{Field: storage.FieldContentType, Type: storage.IndexKeyword},
		},
	}); err != nil {
		t.Fatalf("create test collection: %v", err)
	}
	return name
}

func vec(seed float32) []float32 {
	return []float32{seed, seed + 1, seed + 2, seed + 3, seed + 4, seed + 5, seed + 6, seed + 7}
}

func TestQdrant_EnsureCollectionIsIdempotent(t *testing.T) {
	store := newTestStore(t)
	name := testCollection(t, store, 8)

	// Ensuring the same collection again does not fail (idempotent).
	info, err := store.EnsureCollection(context.Background(), storage.CollectionSpec{
		Name: name,
		Vectors: map[string]storage.VectorParams{
			"dense": {Size: 8, Distance: storage.DistanceCosine},
		},
	})
	if err != nil {
		t.Fatalf("Idempotent EnsureCollection: %v", err)
	}
	if info.VectorSizes["dense"] != 8 {
		t.Errorf("actual dimension = %d; expected 8", info.VectorSizes["dense"])
	}
	if info.VectorDistances["dense"] != storage.DistanceCosine {
		t.Errorf("actual distance = %v; expected cosine", info.VectorDistances["dense"])
	}
}

func TestQdrant_IncompatibleCollectionIsReportedNotDeleted(t *testing.T) {
	store := newTestStore(t)
	name := testCollection(t, store, 8)
	ctx := context.Background()

	_, err := store.EnsureCollection(ctx, storage.CollectionSpec{
		Name: name,
		Vectors: map[string]storage.VectorParams{
			"dense": {Size: 16, Distance: storage.DistanceCosine},
		},
	})
	if !errors.Is(err, storage.ErrIncompatibleCollection) {
		t.Fatalf("error = %v; expected ErrIncompatibleCollection", err)
	}

	exists, err := store.client.CollectionExists(ctx, name)
	if err != nil {
		t.Fatalf("CollectionExists: %v", err)
	}
	if !exists {
		t.Error("the incompatible collection was deleted; it must not be modified or deleted")
	}
}

func TestQdrant_UpsertSearchFilterAndDelete(t *testing.T) {
	store := newTestStore(t)
	name := testCollection(t, store, 8)
	ctx := context.Background()

	points := []storage.VectorPoint{
		{ID: "11111111-1111-1111-1111-111111111111", Vectors: map[string][]float32{"dense": vec(1)}, Payload: map[string]any{
			storage.FieldTenantID: "tenant-a", storage.FieldResourceID: "res-1", storage.FieldContentType: "text/plain",
		}},
		{ID: "22222222-2222-2222-2222-222222222222", Vectors: map[string][]float32{"dense": vec(2)}, Payload: map[string]any{
			storage.FieldTenantID: "tenant-a", storage.FieldResourceID: "res-2", storage.FieldContentType: "text/plain",
		}},
		{ID: "33333333-3333-3333-3333-333333333333", Vectors: map[string][]float32{"dense": vec(3)}, Payload: map[string]any{
			storage.FieldTenantID: "tenant-b", storage.FieldResourceID: "res-3", storage.FieldContentType: "text/plain",
		}},
	}
	if err := store.Upsert(ctx, name, points); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// Reinserting the same points with deterministic identifiers does not
	// duplicate the content.
	if err := store.Upsert(ctx, name, points); err != nil {
		t.Fatalf("Idempotent Upsert: %v", err)
	}
	total, err := store.Count(ctx, name, nil)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if total != 3 {
		t.Fatalf("total points = %d; expected 3 (non-idempotent upsert)", total)
	}

	// Tenant-isolated search: it only returns points from tenant-a.
	results, err := store.Search(ctx, name, storage.SearchQuery{
		VectorName:  "dense",
		Vector:      vec(1),
		Limit:       10,
		Filter:      storage.TenantFilter("tenant-a"),
		WithPayload: true,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("Search returned %d results; expected 2", len(results))
	}
	for _, r := range results {
		if got := r.Payload[storage.FieldTenantID]; got != "tenant-a" {
			t.Errorf("the search returned a point from another tenant: %v", got)
		}
	}

	// Scroll returns all the points of the tenant.
	scrolled, err := store.Scroll(ctx, name, storage.ScrollQuery{
		Limit:       10,
		Filter:      storage.TenantFilter("tenant-a"),
		WithPayload: true,
	})
	if err != nil {
		t.Fatalf("Scroll: %v", err)
	}
	if len(scrolled.Points) != 2 {
		t.Errorf("Scroll returned %d points; expected 2", len(scrolled.Points))
	}

	// Delete by filter: only tenant-a is deleted.
	if _, err := store.DeleteByFilter(ctx, name, *storage.TenantFilter("tenant-a")); err != nil {
		t.Fatalf("DeleteByFilter: %v", err)
	}
	remaining, err := store.Count(ctx, name, nil)
	if err != nil {
		t.Fatalf("Count after delete: %v", err)
	}
	if remaining != 1 {
		t.Errorf("remaining points = %d; expected 1", remaining)
	}
}

func TestQdrant_RejectsInvalidPointID(t *testing.T) {
	store := newTestStore(t)
	name := testCollection(t, store, 8)

	err := store.Upsert(context.Background(), name, []storage.VectorPoint{
		{ID: "no-es-un-uuid", Vectors: map[string][]float32{"dense": vec(1)}},
	})
	if !errors.Is(err, storage.ErrInvalidArgument) {
		t.Fatalf("error = %v; expected ErrInvalidArgument", err)
	}
}

func TestQdrant_RejectsEmptyCollectionName(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.Count(context.Background(), "", nil); !errors.Is(err, storage.ErrInvalidArgument) {
		t.Fatalf("error = %v; expected ErrInvalidArgument", err)
	}
}
