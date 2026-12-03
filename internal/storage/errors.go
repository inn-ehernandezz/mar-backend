// Package storage defines the storage ports consumed by the
// MAR modules (ingestion, indexing and search). The ports are pure
// Go interfaces: they do not depend on any Azure SDK or the Qdrant client. The
// concrete adapters live in the blob, table and qdrant subpackages.
//
// This allows the business logic to be unaware of whether Azurite,
// real Azure or a deployed version of Qdrant is underneath: it only depends on
// these interfaces and on the types defined in this package.
package storage

import "errors"

// Domain errors returned by the adapters. The adapters translate
// their SDK errors into these values so that the business logic does not
// depend on infrastructure details.
var (
	// ErrNotFound indicates that an object, entity or point does not exist.
	ErrNotFound = errors.New("resource not found")

	// ErrConflict indicates an optimistic concurrency (ETag) or uniqueness
	// conflict when creating an entity.
	ErrConflict = errors.New("conflict")

	// ErrPreconditionFailed indicates that a conditional precondition was not
	// met, usually to avoid an accidental overwrite.
	ErrPreconditionFailed = errors.New("precondition not met")

	// ErrIncompatibleCollection indicates that a collection already exists whose
	// schema does not match the expected configuration. It is never deleted nor
	// modified automatically: the problem is reported.
	ErrIncompatibleCollection = errors.New("collection incompatible with the configuration")

	// ErrInvalidTransition indicates a state transition not allowed for
	// a job.
	ErrInvalidTransition = errors.New("state transition not allowed")

	// ErrInvalidArgument indicates invalid input parameters.
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrInvalidTenant indicates that an operation on the vector index was
	// attempted with an empty or malformed tenant. Tenant isolation is
	// mandatory, so these operations are rejected before touching Qdrant.
	ErrInvalidTenant = errors.New("invalid tenant")

	// ErrTenantMismatch indicates that a point declares (in its payload or in
	// the existing index) a tenant different from the authorized one. It
	// prevents a tenant from reading or overwriting another tenant's data.
	ErrTenantMismatch = errors.New("tenant mismatch")
)
