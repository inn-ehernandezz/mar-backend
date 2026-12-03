package qdrant

import (
	"context"
	"errors"
	"testing"

	"mar-backend/internal/storage"
)

// tenantPoint builds a point owned by a tenant, as the processing pipeline
// would produce it.
func tenantPoint(id, tenant, resource string, seed float32) storage.VectorPoint {
	return storage.VectorPoint{
		ID:      id,
		Vectors: map[string][]float32{"dense": vec(seed)},
		Payload: map[string]any{
			storage.FieldTenantID:     tenant,
			storage.FieldResourceID:   resource,
			storage.FieldContentType:  "text/plain",
			storage.FieldIndexVersion: "test:v1",
		},
	}
}

// TestTenantStoreIsolationIntegration proves, against a real Qdrant, that a
// tenant can only read, count, scroll and delete its own points, and that a
// caller filter cannot escape the mandatory tenant condition.
func TestTenantStoreIsolationIntegration(t *testing.T) {
	raw := newTestStore(t)
	name := testCollection(t, raw, 8)
	store := storage.NewTenantStore(raw)

	ctx := context.Background()
	const (
		tenantA = "tenant-a"
		tenantB = "tenant-b"
		idA     = "11111111-1111-1111-1111-111111111111"
		idB     = "22222222-2222-2222-2222-222222222222"
	)
	if err := store.Upsert(ctx, tenantA, name, []storage.VectorPoint{tenantPoint(idA, tenantA, "res-a", 1)}); err != nil {
		t.Fatalf("Upsert tenant-a: %v", err)
	}
	if err := store.Upsert(ctx, tenantB, name, []storage.VectorPoint{tenantPoint(idB, tenantB, "res-b", 2)}); err != nil {
		t.Fatalf("Upsert tenant-b: %v", err)
	}

	// Search only sees the authorized tenant's points.
	hits, err := store.Search(ctx, tenantA, name, storage.SearchQuery{
		VectorName: "dense", Vector: vec(1), Limit: 10, WithPayload: true,
	})
	if err != nil {
		t.Fatalf("Search tenant-a: %v", err)
	}
	if len(hits) != 1 || hits[0].Payload[storage.FieldTenantID] != tenantA {
		t.Fatalf("Search tenant-a returned %+v; expected only tenant-a", hits)
	}

	// A caller filter that tries to force another tenant cannot bypass the
	// mandatory tenant condition.
	bypass, err := store.Search(ctx, tenantA, name, storage.SearchQuery{
		VectorName: "dense", Vector: vec(2), Limit: 10, WithPayload: true,
		Filter: &storage.Filter{Must: []storage.FieldMatch{{Field: storage.FieldTenantID, Value: tenantB}}},
	})
	if err != nil {
		t.Fatalf("Search tenant-a with spoofed filter: %v", err)
	}
	if len(bypass) != 1 || bypass[0].Payload[storage.FieldTenantID] != tenantA {
		t.Fatalf("spoofed filter escaped isolation: %+v", bypass)
	}

	// Count and Scroll are tenant-scoped.
	if n, err := store.Count(ctx, tenantA, name, nil); err != nil || n != 1 {
		t.Fatalf("Count tenant-a = %d, %v; expected 1", n, err)
	}
	if n, err := store.Count(ctx, tenantB, name, nil); err != nil || n != 1 {
		t.Fatalf("Count tenant-b = %d, %v; expected 1", n, err)
	}
	scrolled, err := store.Scroll(ctx, tenantA, name, storage.ScrollQuery{Limit: 10, WithPayload: true})
	if err != nil {
		t.Fatalf("Scroll tenant-a: %v", err)
	}
	if len(scrolled.Points) != 1 || scrolled.Points[0].Payload[storage.FieldTenantID] != tenantA {
		t.Fatalf("Scroll tenant-a returned %+v; expected only tenant-a", scrolled.Points)
	}

	// Get discards points owned by another tenant.
	owned, err := store.Get(ctx, tenantA, name, []string{idA, idB})
	if err != nil {
		t.Fatalf("Get tenant-a: %v", err)
	}
	if len(owned) != 1 || owned[0].ID != idA {
		t.Fatalf("Get tenant-a returned %+v; expected only idA", owned)
	}

	// DeleteByIDs cannot touch another tenant's identifier.
	if err := store.DeleteByIDs(ctx, tenantA, name, []string{idB}); err != nil {
		t.Fatalf("DeleteByIDs tenant-a: %v", err)
	}
	if n, err := store.Count(ctx, tenantB, name, nil); err != nil || n != 1 {
		t.Fatalf("tenant-b lost data: count = %d, %v", n, err)
	}

	// DeleteByFilter only removes the tenant's points.
	deleted, err := store.DeleteByFilter(ctx, tenantA, name, storage.Filter{})
	if err != nil {
		t.Fatalf("DeleteByFilter tenant-a: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("DeleteByFilter tenant-a deleted %d; expected 1", deleted)
	}
	if n, err := store.Count(ctx, tenantA, name, nil); err != nil || n != 0 {
		t.Fatalf("tenant-a not fully deleted: count = %d, %v", n, err)
	}
	if n, err := store.Count(ctx, tenantB, name, nil); err != nil || n != 1 {
		t.Fatalf("DeleteByFilter affected tenant-b: count = %d, %v", n, err)
	}
}

// TestTenantStoreRejectsCrossTenantWritesIntegration proves that a tenant
// cannot overwrite another tenant's data by declaring a foreign tenant in the
// payload or by reusing its deterministic point identifier.
func TestTenantStoreRejectsCrossTenantWritesIntegration(t *testing.T) {
	raw := newTestStore(t)
	name := testCollection(t, raw, 8)
	store := storage.NewTenantStore(raw)
	ctx := context.Background()

	const (
		tenantA = "tenant-a"
		tenantB = "tenant-b"
		idB     = "33333333-3333-3333-3333-333333333333"
	)
	if err := store.Upsert(ctx, tenantB, name, []storage.VectorPoint{tenantPoint(idB, tenantB, "res-b", 3)}); err != nil {
		t.Fatalf("Upsert tenant-b: %v", err)
	}

	// A payload that declares another tenant is rejected.
	if err := store.Upsert(ctx, tenantA, name, []storage.VectorPoint{
		tenantPoint("44444444-4444-4444-4444-444444444444", tenantB, "res-x", 4),
	}); !errors.Is(err, storage.ErrTenantMismatch) {
		t.Fatalf("foreign payload error = %v; expected ErrTenantMismatch", err)
	}

	// Reusing another tenant's identifier is rejected.
	if err := store.Upsert(ctx, tenantA, name, []storage.VectorPoint{
		tenantPoint(idB, tenantA, "res-a", 5),
	}); !errors.Is(err, storage.ErrTenantMismatch) {
		t.Fatalf("foreign point id error = %v; expected ErrTenantMismatch", err)
	}

	// tenant-b's data is intact.
	points, err := store.Get(ctx, tenantB, name, []string{idB})
	if err != nil || len(points) != 1 || points[0].Payload[storage.FieldResourceID] != "res-b" {
		t.Fatalf("tenant-b data was overwritten: %+v, %v", points, err)
	}
}
