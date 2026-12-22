package storage

import (
	"context"
	"io"
	"time"
)

// ObjectStore is the object (blob) storage port. It abstracts Azure
// Blob Storage (Azurite locally, real Azure in production) without exposing
// SDK details.
type ObjectStore interface {
	// EnsureContainer creates the container if it does not exist. It is idempotent.
	EnsureContainer(ctx context.Context, container string) error
	// Put uploads an object by reading it from an io.Reader, without loading it
	// entirely into memory.
	Put(ctx context.Context, in PutObjectInput) (ObjectInfo, error)
	// Get downloads an object and returns a streaming reader. The caller is
	// responsible for closing Body.
	Get(ctx context.Context, container, name string) (ObjectReader, error)
	// Stat returns the metadata of an object without downloading its content.
	Stat(ctx context.Context, container, name string) (ObjectInfo, error)
	// Exists indicates whether an object exists.
	Exists(ctx context.Context, container, name string) (bool, error)
	// Delete removes an object. It is idempotent: deleting something nonexistent
	// is not an error.
	Delete(ctx context.Context, container, name string) error
	// List enumerates objects by prefix with continuation pagination.
	List(ctx context.Context, in ListOptions) (ListResult, error)
	// Ping checks the availability of the storage service.
	Ping(ctx context.Context) error
}

// PutObjectInput describes an object upload.
type PutObjectInput struct {
	Container string
	Name      string
	Body      io.Reader
	// Size is the size in bytes if known; 0 if unknown.
	Size int64
	// ContentType is the MIME type of the object. It is preserved as metadata.
	ContentType string
	// Metadata is additional application-defined metadata.
	Metadata map[string]string
	// ContentHash is the integrity hash computed by the producer (e.g.
	// SHA-256 in hexadecimal). It is optional.
	ContentHash string
	// IfNoneMatch prevents accidentally overwriting an existing object.
	IfNoneMatch bool
}

// ObjectInfo describes a stored object.
type ObjectInfo struct {
	Container    string
	Name         string
	ContentType  string
	Size         int64
	ETag         string
	LastModified time.Time
	Metadata     map[string]string
}

// ObjectReader combines the streaming content with its metadata.
type ObjectReader struct {
	Info ObjectInfo
	Body io.ReadCloser
}

// ListOptions describes a listing request by prefix.
type ListOptions struct {
	Container string
	Prefix    string
	// MaxResults bounds the number of items per page. If 0, a default value from
	// the adapter is applied.
	MaxResults int32
	// Continuation is the token returned by a previous call; empty for the
	// first page.
	Continuation string
}

// ListResult is the paginated result of a listing.
type ListResult struct {
	Items []ObjectInfo
	// Continuation is the token to request the next page. Empty if there are no
	// more results.
	Continuation string
}

// OriginalReader opens the original associated with a tenant-owned resource.
type OriginalReader interface {
	OpenOriginal(context.Context, string, string) (ObjectReader, error)
}

// OpenOriginal uses the owner contract when configured, or the embedded store.
func OpenOriginal(ctx context.Context, owner OriginalReader, objects ObjectStore, container string, resource Resource) (ObjectReader, error) {
	if err := ValidateTenantID(resource.TenantID); err != nil {
		return ObjectReader{}, err
	}
	if owner != nil {
		return owner.OpenOriginal(ctx, resource.TenantID, resource.ResourceID)
	}
	return objects.Get(ctx, container, resource.BlobPath)
}
