package storage

import (
	"context"
	"fmt"
	"time"
)

// JobStatus is the operational state of a processing job.
type JobStatus string

// Possible states of a job.
const (
	JobPending    JobStatus = "PENDING"
	JobQueued     JobStatus = "QUEUED"
	JobProcessing JobStatus = "PROCESSING"
	JobCompleted  JobStatus = "COMPLETED"
	JobFailed     JobStatus = "FAILED"
	JobCancelled  JobStatus = "CANCELLED"
)

// jobTransitions defines the transitions allowed from each state.
// COMPLETED, FAILED and CANCELLED are terminal states: they do not allow an
// exit. Retries of an in-progress job increment Attempts without changing
// state, which is why no "backward" transitions appear.
var jobTransitions = map[JobStatus][]JobStatus{
	JobPending:    {JobQueued, JobCancelled, JobFailed},
	JobQueued:     {JobProcessing, JobCancelled, JobFailed},
	JobProcessing: {JobCompleted, JobFailed, JobCancelled},
	JobCompleted:  {},
	JobFailed:     {},
	JobCancelled:  {},
}

// IsTerminal indicates whether a state allows no further transitions.
func (s JobStatus) IsTerminal() bool {
	switch s {
	case JobCompleted, JobFailed, JobCancelled:
		return true
	default:
		return false
	}
}

// ValidateJobTransition validates a state change. A transition to the same
// state is valid (a progress update does not change the state).
func ValidateJobTransition(from, to JobStatus) error {
	if from == to {
		return nil
	}
	allowed, ok := jobTransitions[from]
	if !ok {
		return fmt.Errorf("%w: unknown source state %q", ErrInvalidTransition, from)
	}
	for _, candidate := range allowed {
		if candidate == to {
			return nil
		}
	}
	return fmt.Errorf("%w: %s → %s", ErrInvalidTransition, from, to)
}

// Job is a processing job associated with a resource. It is a domain type: it
// contains no SDK dependency.
type Job struct {
	TenantID      string     `json:"tenant_id"`
	JobID         string     `json:"job_id"`
	ResourceID    string     `json:"resource_id"`
	JobType       string     `json:"job_type"`
	Status        JobStatus  `json:"status"`
	Progress      int32      `json:"progress"`
	Attempts      int32      `json:"attempts"`
	Stage         string     `json:"stage"`
	Pipeline      string     `json:"pipeline"`
	ErrorStage    string     `json:"error_stage"`
	CommitStarted bool       `json:"commit_started"`
	LeaseUntil    *time.Time `json:"lease_until"`
	DispatchID    string     `json:"dispatch_id"`
	DispatchAt    *time.Time `json:"dispatch_at"`
	RequestID     string     `json:"request_id"`
	ErrorCode     string     `json:"error_code"`
	ErrorMessage  string     `json:"error_message"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	StartedAt     *time.Time `json:"started_at"`
	CompletedAt   *time.Time `json:"completed_at"`
	SchemaVersion int        `json:"schema_version"`
	// ETag is the optimistic concurrency token. It is not part of the business
	// logic: it is assigned by the storage and required in conditional
	// updates.
	ETag string `json:"etag"`
}

// Validate checks the required fields of a job.
func (j Job) Validate() error {
	if j.TenantID == "" {
		return fmt.Errorf("%w: tenant_id required in the job", ErrInvalidArgument)
	}
	if j.JobID == "" {
		return fmt.Errorf("%w: job_id required", ErrInvalidArgument)
	}
	if j.ResourceID == "" {
		return fmt.Errorf("%w: resource_id required", ErrInvalidArgument)
	}
	if j.JobType == "" {
		return fmt.Errorf("%w: job_type required", ErrInvalidArgument)
	}
	if _, ok := jobTransitions[j.Status]; !ok {
		return fmt.Errorf("%w: unknown job state %q", ErrInvalidArgument, j.Status)
	}
	if j.Progress < 0 || j.Progress > 100 {
		return fmt.Errorf("%w: progress out of range [0,100]: %d", ErrInvalidArgument, j.Progress)
	}
	return nil
}

// JobQuery describes a paginated listing of jobs of a tenant.
type JobQuery struct {
	// TenantID is required: the listing is always isolated per tenant.
	TenantID string
	// ResourceID, if given, filters the jobs of a specific resource.
	ResourceID string
	// Status, if given, filters by state.
	Status JobStatus
	// Limit bounds the number of jobs per page. If 0, a default value from
	// the adapter is applied.
	Limit int32
	// Continuation is the token returned by a previous call; empty for
	// the first page.
	Continuation string
}

// JobPage is a page of jobs.
type JobPage struct {
	Items []Job
	// Continuation is the token to request the next page. Empty if there are no
	// more results.
	Continuation string
}

// JobRepository is the job persistence port. Table Storage is the
// source of truth for its operational state.
type JobRepository interface {
	// Create persists a new job. It is idempotent: if a job
	// with the same identifier already exists, it returns the existing one
	// without modifying it.
	Create(ctx context.Context, j Job) (Job, error)
	// Get retrieves a job by identifier. The tenant is required to
	// guarantee isolation even in direct accesses.
	Get(ctx context.Context, tenantID, jobID string) (Job, error)
	// Update updates a job applying optimistic concurrency via
	// ETag and validating the state transition. An empty ETag forces an
	// unconditional write.
	Update(ctx context.Context, j Job, ifMatch string) (Job, error)
	// List enumerates the jobs of a tenant in a paginated way.
	List(ctx context.Context, q JobQuery) (JobPage, error)
}
