package storage

import (
	"context"
	"fmt"
)

// maxTenantLen mirrors the limit enforced by the HTTP tenant middleware. The
// port validates it independently so it cannot be misused from a caller that
// skips the API layer (defense in depth).
const maxTenantLen = 128

// TenantVectorStore is the tenant-isolated vector index port consumed by the
// business modules (indexing and search). Every data operation requires the
// authorized tenant as its first argument, so isolation cannot be forgotten:
// the concrete qdrant adapter does not implement this interface, which makes it
// impossible to inject it where a TenantVectorStore is expected.
//
// The mandatory tenant condition is applied by the implementation
// (TenantStore). Caller-provided filters are merged into it and can never
// replace or contradict it. Administrative operations (Ping, EnsureCollection,
// Close) are not tenant-scoped.
type TenantVectorStore interface {
	// Upsert inserts or updates points bounded to the tenant. It rejects
	// points whose payload declares a different tenant and point identifiers
	// already owned by another tenant.
	Upsert(ctx context.Context, tenantID, collection string, points []VectorPoint) error
	// Search returns the points most similar to the query vector, restricted
	// to the tenant.
	Search(ctx context.Context, tenantID, collection string, query SearchQuery) ([]ScoredPoint, error)
	// Get retrieves points by identifier, discarding those owned by another
	// tenant.
	Get(ctx context.Context, tenantID, collection string, ids []string) ([]VectorPoint, error)
	// DeleteByIDs deletes the points of the tenant among the given identifiers.
	DeleteByIDs(ctx context.Context, tenantID, collection string, ids []string) error
	// DeleteByFilter deletes the tenant points matching the filter and returns
	// how many were deleted.
	DeleteByFilter(ctx context.Context, tenantID, collection string, filter Filter) (uint64, error)
	// Scroll enumerates the tenant points in a paginated way.
	Scroll(ctx context.Context, tenantID, collection string, query ScrollQuery) (ScrollResult, error)
	// Count counts the tenant points matching the filter.
	Count(ctx context.Context, tenantID, collection string, filter *Filter) (uint64, error)
	// EnsureCollection creates the collection idempotently (administrative).
	EnsureCollection(ctx context.Context, spec CollectionSpec) (CollectionInfo, error)
	// Ping checks the availability of the vector service (administrative).
	Ping(ctx context.Context) error
	// Close releases the client resources (administrative).
	Close() error
}

// TenantStore is the mandatory mechanism that centralizes tenant isolation in
// the vector index. It wraps a raw VectorStore and is the only vector
// implementation exposed to the business modules.
//
// The tenant is a parameter of every data operation rather than a field bound
// at construction time because the processing pipeline is a singleton that
// serves requests from several tenants; binding the tenant per call makes
// isolation a per-operation invariant instead of a per-object one.
type TenantStore struct {
	inner VectorStore
}

// Compile-time check that the wrapper satisfies the tenant-isolated port.
var _ TenantVectorStore = (*TenantStore)(nil)

// NewTenantStore builds the tenant-isolated view over a raw vector adapter.
func NewTenantStore(inner VectorStore) *TenantStore {
	return &TenantStore{inner: inner}
}

// EnsureCollection delegates the administrative collection creation.
func (s *TenantStore) EnsureCollection(ctx context.Context, spec CollectionSpec) (CollectionInfo, error) {
	return s.inner.EnsureCollection(ctx, spec)
}

// Ping delegates the availability check.
func (s *TenantStore) Ping(ctx context.Context) error { return s.inner.Ping(ctx) }

// Close releases the underlying client resources.
func (s *TenantStore) Close() error { return s.inner.Close() }

// Upsert writes the given points under the authorized tenant. It forces the
// tenant in the payload, rejects points that declare a different tenant and
// refuses identifiers already owned by another tenant, so a buggy or malicious
// caller cannot overwrite another tenant's data.
func (s *TenantStore) Upsert(ctx context.Context, tenantID, collection string, points []VectorPoint) error {
	if err := requireTenant(tenantID); err != nil {
		return err
	}
	if len(points) == 0 {
		return nil
	}

	ids := make([]string, len(points))
	for i := range points {
		if err := enforceTenantPayload(tenantID, &points[i]); err != nil {
			return err
		}
		ids[i] = points[i].ID
	}
	if err := s.rejectForeignIDs(ctx, tenantID, collection, ids); err != nil {
		return err
	}
	return s.inner.Upsert(ctx, collection, points)
}

// Search restricts the query to the tenant. The caller filter is merged with
// the mandatory tenant condition, which cannot be overridden.
func (s *TenantStore) Search(ctx context.Context, tenantID, collection string, query SearchQuery) ([]ScoredPoint, error) {
	if err := requireTenant(tenantID); err != nil {
		return nil, err
	}
	query.Filter = scopeFilter(tenantID, query.Filter)
	return s.inner.Search(ctx, collection, query)
}

// Get retrieves the points that belong to the tenant. Points owned by another
// tenant are not returned, even if their identifier is known.
func (s *TenantStore) Get(ctx context.Context, tenantID, collection string, ids []string) ([]VectorPoint, error) {
	if err := requireTenant(tenantID); err != nil {
		return nil, err
	}
	points, err := s.inner.Get(ctx, collection, ids)
	if err != nil {
		return nil, err
	}
	owned := make([]VectorPoint, 0, len(points))
	for _, point := range points {
		if pointTenant(point) == tenantID {
			owned = append(owned, point)
		}
	}
	return owned, nil
}

// DeleteByIDs deletes only the given identifiers that belong to the tenant.
// Another tenant's points can never be removed by guessing their identifier.
func (s *TenantStore) DeleteByIDs(ctx context.Context, tenantID, collection string, ids []string) error {
	if err := requireTenant(tenantID); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	owned, err := s.ownedIDs(ctx, tenantID, collection, ids)
	if err != nil {
		return err
	}
	if len(owned) == 0 {
		return nil
	}
	return s.inner.DeleteByIDs(ctx, collection, owned)
}

// DeleteByFilter deletes the tenant points matching the filter. The mandatory
// tenant condition is merged into the filter.
func (s *TenantStore) DeleteByFilter(ctx context.Context, tenantID, collection string, filter Filter) (uint64, error) {
	if err := requireTenant(tenantID); err != nil {
		return 0, err
	}
	scoped := scopeFilter(tenantID, &filter)
	return s.inner.DeleteByFilter(ctx, collection, *scoped)
}

// Scroll enumerates the tenant points. The mandatory tenant condition is
// merged into the query filter.
func (s *TenantStore) Scroll(ctx context.Context, tenantID, collection string, query ScrollQuery) (ScrollResult, error) {
	if err := requireTenant(tenantID); err != nil {
		return ScrollResult{}, err
	}
	query.Filter = scopeFilter(tenantID, query.Filter)
	return s.inner.Scroll(ctx, collection, query)
}

// Count counts the tenant points matching the filter. The mandatory tenant
// condition is merged into the filter.
func (s *TenantStore) Count(ctx context.Context, tenantID, collection string, filter *Filter) (uint64, error) {
	if err := requireTenant(tenantID); err != nil {
		return 0, err
	}
	return s.inner.Count(ctx, collection, scopeFilter(tenantID, filter))
}

// ownedIDs returns the subset of identifiers that currently belong to the
// tenant, read from the raw index.
func (s *TenantStore) ownedIDs(ctx context.Context, tenantID, collection string, ids []string) ([]string, error) {
	points, err := s.inner.Get(ctx, collection, ids)
	if err != nil {
		return nil, err
	}
	owned := make([]string, 0, len(points))
	for _, point := range points {
		if pointTenant(point) == tenantID {
			owned = append(owned, point.ID)
		}
	}
	return owned, nil
}

// rejectForeignIDs refuses the upsert when any of the identifiers already
// exists under a different tenant. It closes the last cross-tenant write door:
// reusing another tenant's deterministic identifier.
func (s *TenantStore) rejectForeignIDs(ctx context.Context, tenantID, collection string, ids []string) error {
	existing, err := s.inner.Get(ctx, collection, ids)
	if err != nil {
		return err
	}
	for _, point := range existing {
		if owner := pointTenant(point); owner != tenantID {
			return fmt.Errorf("%w: point %q already belongs to another tenant",
				ErrTenantMismatch, point.ID)
		}
	}
	return nil
}

// scopeFilter returns the filter that the raw adapter will apply: the
// authorized tenant is always required, and any tenant condition coming from
// the caller is dropped so it can neither replace nor contradict it.
func scopeFilter(tenantID string, caller *Filter) *Filter {
	must := []FieldMatch{{Field: FieldTenantID, Value: tenantID}}
	if caller == nil {
		return &Filter{Must: must}
	}
	must = append(must, withoutTenantMatch(caller.Must)...)
	return &Filter{
		Must:    must,
		Should:  withoutTenantMatch(caller.Should),
		MustNot: withoutTenantMatch(caller.MustNot),
	}
}

// withoutTenantMatch copies the conditions, removing any reference to the
// tenant field.
func withoutTenantMatch(matches []FieldMatch) []FieldMatch {
	if len(matches) == 0 {
		return nil
	}
	out := make([]FieldMatch, 0, len(matches))
	for _, match := range matches {
		if match.Field == FieldTenantID {
			continue
		}
		out = append(out, match)
	}
	return out
}

// enforceTenantPayload validates or completes the tenant in the point payload.
func enforceTenantPayload(tenantID string, point *VectorPoint) error {
	if point.Payload == nil {
		point.Payload = map[string]any{FieldTenantID: tenantID}
		return nil
	}
	if raw, ok := point.Payload[FieldTenantID]; ok {
		if value, ok := raw.(string); !ok || value != tenantID {
			return fmt.Errorf("%w: point %q declares tenant %v, authorized tenant is %q",
				ErrTenantMismatch, point.ID, raw, tenantID)
		}
		return nil
	}
	point.Payload[FieldTenantID] = tenantID
	return nil
}

// pointTenant reads the tenant declared in a point payload.
func pointTenant(point VectorPoint) string {
	value, _ := point.Payload[FieldTenantID].(string)
	return value
}

// requireTenant rejects empty or malformed tenants before any operation
// reaches the vector adapter.
func requireTenant(tenantID string) error {
	if !validTenantID(tenantID) {
		return fmt.Errorf("%w: %q", ErrInvalidTenant, tenantID)
	}
	return nil
}

// validTenantID accepts short tenant identifiers without characters that could
// be injected into storage paths or filters. It mirrors the rule enforced by
// the HTTP tenant middleware.
func validTenantID(s string) bool {
	if len(s) == 0 || len(s) > maxTenantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch >= 'a' && ch <= 'z',
			ch >= 'A' && ch <= 'Z',
			ch >= '0' && ch <= '9',
			ch == '-', ch == '_', ch == '.':
		default:
			return false
		}
	}
	return true
}
