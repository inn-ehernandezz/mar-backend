package storage

import "context"

// Distance is the similarity metric of a vector space.
type Distance int

// Supported similarity metrics.
const (
	DistanceUnspecified Distance = iota
	DistanceCosine
	DistanceEuclid
	DistanceDot
	DistanceManhattan
)

// VectorParams describes the configuration of a named vector.
type VectorParams struct {
	// Size is the dimension of the vector. It must be greater than zero.
	Size uint64
	// Distance is the similarity metric.
	Distance Distance
}

// PayloadIndexType is the payload index type.
type PayloadIndexType int

// Supported payload index types.
const (
	IndexKeyword PayloadIndexType = iota
	IndexInteger
	IndexFloat
	IndexBool
	IndexDatetime
)

// PayloadIndex describes an index on a payload field.
type PayloadIndex struct {
	Field string
	Type  PayloadIndexType
}

// CollectionSpec describes the desired schema of a vector collection.
type CollectionSpec struct {
	Name string
	// Vectors associates a logical vector name with its parameters. A
	// collection can have several named vectors (dense, sparse, etc.).
	Vectors map[string]VectorParams
	// Indexes are the payload indexes that must exist.
	Indexes []PayloadIndex
}

// CollectionInfo describes the actual schema of an existing collection.
type CollectionInfo struct {
	Name string
	// VectorSizes associates the vector name with its actual dimension.
	VectorSizes map[string]uint64
	// VectorDistances associates the vector name with its actual metric.
	VectorDistances map[string]Distance
}

// VectorPoint is a point in the vector index.
type VectorPoint struct {
	// ID is the point identifier. It must be deterministic to guarantee
	// the idempotency of reinsertions.
	ID string
	// Vectors associates a vector name with its values.
	Vectors map[string][]float32
	// Payload is the point metadata.
	Payload map[string]any
}

// FieldMatch is an equality condition on a payload field.
type FieldMatch struct {
	Field string
	Value string
}

// Filter is a metadata filter. Only equality is supported, which is what the
// current access patterns need (tenant isolation and deletion by resource).
type Filter struct {
	// Must requires all conditions to be met.
	Must []FieldMatch
	// Should requires at least one condition to be met when there are conditions.
	Should []FieldMatch
	// MustNot requires no condition to be met.
	MustNot []FieldMatch
}

// TenantFilter builds the filter that isolates a tenant. It is the mandatory
// mechanism to guarantee isolation in operations on the vector index.
func TenantFilter(tenantID string, extra ...FieldMatch) *Filter {
	must := make([]FieldMatch, 0, 1+len(extra))
	must = append(must, FieldMatch{Field: FieldTenantID, Value: tenantID})
	must = append(must, extra...)
	return &Filter{Must: must}
}

// ScoredPoint is a point returned by a search, with its score.
type ScoredPoint struct {
	ID      string
	Score   float32
	Payload map[string]any
}

// SearchQuery describes a similarity search.
type SearchQuery struct {
	// VectorName identifies the named vector to use. If empty, the collection's
	// default vector is used.
	VectorName string
	Vector     []float32
	Limit      uint64
	Offset     uint64
	Filter     *Filter
	// WithPayload requests including the payload in the results.
	WithPayload bool
}

// ScrollQuery describes a paginated enumeration of points.
type ScrollQuery struct {
	Limit       uint32
	Offset      string
	Filter      *Filter
	WithPayload bool
}

// ScrollResult is the paginated result of an enumeration.
type ScrollResult struct {
	Points []VectorPoint
	// NextOffset is the offset for the next page. Empty if there are no more
	// results.
	NextOffset string
}

// VectorStore is the vector index port. Each collection corresponds to an
// embedding model; vectors from different models are never compared.
type VectorStore interface {
	// Ping checks the availability of the vector service.
	Ping(ctx context.Context) error
	// EnsureCollection creates the collection idempotently and validates that an
	// existing collection is compatible. It never deletes nor modifies an
	// incompatible collection: it returns ErrIncompatibleCollection.
	EnsureCollection(ctx context.Context, spec CollectionSpec) (CollectionInfo, error)
	// Upsert inserts or updates points idempotently.
	Upsert(ctx context.Context, collection string, points []VectorPoint) error
	// Get retrieves points by identifier.
	Get(ctx context.Context, collection string, ids []string) ([]VectorPoint, error)
	// Search returns the points most similar to the query vector.
	Search(ctx context.Context, collection string, query SearchQuery) ([]ScoredPoint, error)
	// DeleteByIDs deletes points by identifier.
	DeleteByIDs(ctx context.Context, collection string, ids []string) error
	// DeleteByFilter deletes the points that match the filter and returns how many
	// were deleted.
	DeleteByFilter(ctx context.Context, collection string, filter Filter) (uint64, error)
	// Scroll enumerates points in a paginated way.
	Scroll(ctx context.Context, collection string, query ScrollQuery) (ScrollResult, error)
	// Count counts the points that match the filter.
	Count(ctx context.Context, collection string, filter *Filter) (uint64, error)
	// Close releases the client resources.
	Close() error
}
