package storage

import (
	"context"
	"fmt"
	"time"
)

// EntitySchemaVersion is the schema version of the entities persisted in
// Table Storage (resources and jobs).
const EntitySchemaVersion = 1

// ResourceStatus describes the lifecycle state of a resource. The initial set
// is deliberately minimal; ingestion (Phase 3) will extend it according to its
// real needs.
type ResourceStatus string

// Initial states of a resource.
const (
	// ResourcePending: registered, its content not yet confirmed in Blob.
	ResourcePending ResourceStatus = "PENDING"
	// ResourceStored: original stored and verified in Blob.
	ResourceStored ResourceStatus = "STORED"
	// ResourceProcessed: processed (extraction, fragmentation and indexing).
	ResourceProcessed ResourceStatus = "PROCESSED"
	// ResourceFailed: the resource processing ended with an error.
	ResourceFailed ResourceStatus = "FAILED"
)

// validResourceStatuses allows validating the writing of known states.
var validResourceStatuses = map[ResourceStatus]struct{}{
	ResourcePending:   {},
	ResourceStored:    {},
	ResourceProcessed: {},
	ResourceFailed:    {},
}

// Resource is a resource (document, image, audio or video) registered by
// MAR. It is a domain type: it contains no SDK dependency.
type Resource struct {
	TenantID      string
	ResourceID    string
	FileName      string
	ContentType   string
	FileSize      int64
	BlobPath      string
	ContentHash   string
	IndexVersion  string
	Status        ResourceStatus
	CreatedAt     time.Time
	UpdatedAt     time.Time
	SchemaVersion int
	// ETag is the optimistic concurrency token. It is not part of the business
	// logic: it is assigned by the storage and required in conditional
	// updates.
	ETag string
}

// Validate checks the required fields of a resource.
func (r Resource) Validate() error {
	if r.TenantID == "" {
		return fmt.Errorf("%w: tenant_id required in the resource", ErrInvalidArgument)
	}
	if r.ResourceID == "" {
		return fmt.Errorf("%w: resource_id required", ErrInvalidArgument)
	}
	if r.FileName == "" {
		return fmt.Errorf("%w: file_name required", ErrInvalidArgument)
	}
	if _, ok := validResourceStatuses[r.Status]; !ok {
		return fmt.Errorf("%w: unknown resource state %q", ErrInvalidArgument, r.Status)
	}
	return nil
}

// ResourceQuery describes a paginated listing of resources of a tenant.
type ResourceQuery struct {
	// TenantID is required: the listing is always isolated per tenant.
	TenantID string
	// Limit bounds the number of resources per page. If 0, a default value
	// from the adapter is applied.
	Limit int32
	// Continuation is the token returned by a previous call; empty for
	// the first page.
	Continuation string
}

// ResourcePage is a page of resources.
type ResourcePage struct {
	Items []Resource
	// Continuation is the token to request the next page. Empty if there are no
	// more results.
	Continuation string
}

// ResourceRepository is the resource persistence port. Table Storage is
// the source of truth for its operational metadata.
type ResourceRepository interface {
	// Create persists a new resource. It is idempotent: if a resource
	// with the same identifier already exists, it returns the existing one
	// without modifying it.
	Create(ctx context.Context, r Resource) (Resource, error)
	// Get retrieves a resource by identifier. The tenant is required to
	// guarantee isolation even in direct accesses.
	Get(ctx context.Context, tenantID, resourceID string) (Resource, error)
	// Update updates a resource applying optimistic concurrency via
	// ETag. An empty ETag forces an unconditional write.
	Update(ctx context.Context, r Resource, ifMatch string) (Resource, error)
	// List enumerates the resources of a tenant in a paginated way.
	List(ctx context.Context, q ResourceQuery) (ResourcePage, error)
}
