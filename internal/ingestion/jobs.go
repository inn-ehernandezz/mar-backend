package ingestion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"mar-backend/internal/platform/ids"
	"mar-backend/internal/storage"
)

// JobReader reads authoritative job state within a tenant.
type JobReader interface {
	Get(context.Context, string, string) (storage.Job, error)
}

// JobSubmitter accepts a recoverable resource submission.
type JobSubmitter interface {
	Submit(context.Context, storage.JobSubmission) (storage.Job, error)
}

// JobOperations is the private worker workflow.
type JobOperations interface {
	JobReader
	Update(context.Context, storage.Job, string) (storage.Job, error)
	Retry(context.Context, storage.Job, string) error
}

// JobService owns job state, routing and the transactional outbox.
type JobService struct {
	Store     storage.IngestionJobs
	WakeRelay func()
}

// Get reads job state from the authoritative table.
func (s *JobService) Get(ctx context.Context, tenant, id string) (storage.Job, error) {
	if err := validateTarget(tenant, id); err != nil {
		return storage.Job{}, err
	}
	return s.Store.Get(ctx, tenant, strings.ToLower(id))
}

// Submit records a job and its initial outbox entry in one transaction.
func (s *JobService) Submit(ctx context.Context, intent storage.JobSubmission) (storage.Job, error) {
	if err := storage.ValidateTenantID(intent.TenantID); err != nil {
		return storage.Job{}, err
	}
	if !ids.Valid(intent.JobID) || !ids.Valid(intent.ResourceID) || !ids.Valid(intent.RequestID) ||
		!supportedJob(intent.JobType) ||
		(intent.JobType == transcriptJobType && intent.Pipeline != "audio" && intent.Pipeline != "video") ||
		(intent.JobType == imageJobType && intent.Pipeline != "image") ||
		((intent.JobType == jobType || intent.JobType == documentJobType) && intent.Pipeline != "") {
		return storage.Job{}, storage.ErrInvalidArgument
	}
	job := storage.Job{
		TenantID: intent.TenantID, JobID: strings.ToLower(intent.JobID), ResourceID: strings.ToLower(intent.ResourceID),
		JobType: intent.JobType, Pipeline: intent.Pipeline, RequestID: intent.RequestID,
		Status: storage.JobQueued, Stage: "queued",
	}
	queued, err := s.enqueue(ctx, job, 1, time.Now(), "")
	if errors.Is(err, storage.ErrConflict) {
		queued, err = s.Get(ctx, job.TenantID, job.JobID)
		if err == nil && queued.ResourceID != job.ResourceID {
			return storage.Job{}, storage.ErrConflict
		}
	}
	return queued, err
}

// Update applies a conditional claim, progress update or completion from a worker.
func (s *JobService) Update(ctx context.Context, next storage.Job, etag string) (storage.Job, error) {
	current, err := s.Get(ctx, next.TenantID, next.JobID)
	if err != nil {
		return storage.Job{}, err
	}
	if etag == "" || etag == "*" || current.ETag != etag || current.Status.IsTerminal() ||
		next.ResourceID != current.ResourceID || next.JobType != current.JobType ||
		next.Attempts > maxAttempts || next.Progress < current.Progress ||
		(current.CommitStarted && !next.CommitStarted) ||
		(!current.CommitStarted && next.CommitStarted && (next.Status != storage.JobProcessing || next.Stage != "publishing")) {
		return storage.Job{}, storage.ErrConflict
	}
	switch next.Status {
	case storage.JobProcessing:
		if next.LeaseUntil == nil ||
			(current.LeaseUntil == nil && next.Attempts != current.Attempts+1) ||
			(current.LeaseUntil != nil && next.Attempts != current.Attempts) {
			return storage.Job{}, storage.ErrConflict
		}
	case storage.JobCompleted, storage.JobFailed:
		if current.Status != storage.JobProcessing || current.LeaseUntil == nil || next.LeaseUntil != nil ||
			next.Attempts != current.Attempts || next.CompletedAt == nil {
			return storage.Job{}, storage.ErrConflict
		}
	default:
		// Cancellation uses the owner operation with the publication cutoff.
		return storage.Job{}, storage.ErrConflict
	}
	// Workers can change execution state. Creation and dispatch metadata belong to Jobs.
	next.RequestID, next.CreatedAt = current.RequestID, current.CreatedAt
	next.DispatchID, next.DispatchAt, next.SchemaVersion = current.DispatchID, current.DispatchAt, current.SchemaVersion
	return s.Store.Update(ctx, next, etag)
}

// Retry conditionally schedules the next attempt and clears the current lease.
func (s *JobService) Retry(ctx context.Context, job storage.Job, reason string) error {
	current, err := s.Get(ctx, job.TenantID, job.JobID)
	if err != nil {
		return err
	}
	if job.ETag == "" || job.ETag != current.ETag || current.Status != storage.JobProcessing ||
		current.LeaseUntil == nil || current.Attempts < 1 || current.Attempts >= maxAttempts {
		return storage.ErrConflict
	}
	current.LeaseUntil = nil
	current.ErrorStage = current.Stage
	current.Stage = "retry_scheduled"
	current.ErrorCode, current.ErrorMessage = reason, "The job stage will be retried"
	delay := 5 * time.Second * (1 << (current.Attempts - 1))
	_, err = s.enqueue(ctx, current, current.Attempts+1, time.Now().Add(delay), "")
	return err
}

// Cancel transitions an unfinished job before it has permission to publish.
func (s *JobService) Cancel(ctx context.Context, tenant, id string) (storage.Job, error) {
	for range 5 {
		job, err := s.Get(ctx, tenant, id)
		if err != nil {
			return storage.Job{}, err
		}
		if job.Status == storage.JobCancelled {
			return job, nil
		}
		if job.Status.IsTerminal() || job.CommitStarted {
			return storage.Job{}, storage.ErrConflict
		}
		finish(&job, storage.JobCancelled, "cancelled")
		job.ErrorCode, job.ErrorMessage, job.ErrorStage = "", "", ""
		job, err = s.Store.Update(ctx, job, job.ETag)
		if !errors.Is(err, storage.ErrConflict) && !errors.Is(err, storage.ErrInvalidTransition) {
			return job, err
		}
	}
	return storage.Job{}, storage.ErrConflict
}

func (s *JobService) enqueue(ctx context.Context, job storage.Job, attempt int32, available time.Time, suffix string) (storage.Job, error) {
	body, err := json.Marshal(Event{
		Version: 1, TenantID: job.TenantID, JobID: job.JobID,
		ResourceID: job.ResourceID, RequestID: job.RequestID, Attempt: attempt,
	})
	if err != nil {
		return storage.Job{}, err
	}
	result, err := s.Store.Enqueue(ctx, job, storage.OutboxEntry{
		TenantID: job.TenantID, ID: fmt.Sprintf("%s:%d%s", job.JobID, attempt, suffix),
		Body: body, Route: jobRoute(job), AvailableAt: available,
	})
	if err == nil && s.WakeRelay != nil {
		s.WakeRelay()
	}
	return result, err
}

func finish(job *storage.Job, status storage.JobStatus, stage string) {
	now := time.Now().UTC()
	job.Status, job.Stage = status, stage
	job.CompletedAt, job.LeaseUntil = &now, nil
}
