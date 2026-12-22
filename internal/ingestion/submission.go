package ingestion

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"mar-backend/internal/platform/logging"
	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

func (s *Service) saveSubmission(ctx context.Context, resource storage.Resource, jobID, requestID, kind string) (storage.JobSubmission, error) {
	intent := storage.JobSubmission{
		TenantID: resource.TenantID, ResourceID: resource.ResourceID, JobID: jobID,
		JobType: kind, RequestID: requestID,
	}
	if kind == transcriptJobType {
		intent.Pipeline = processing.MediaPipeline(resource.ContentType)
	} else if kind == imageJobType {
		intent.Pipeline = "image"
	}
	if s.Submissions == nil {
		return intent, nil
	}
	return s.Submissions.Save(ctx, intent)
}

func (s *Service) submitJob(ctx context.Context, intent storage.JobSubmission) (storage.Job, error) {
	job, err := s.Jobs.Submit(ctx, intent)
	if err != nil {
		return storage.Job{}, err
	}
	if s.Submissions != nil {
		if err := s.Submissions.Confirm(ctx, intent); err != nil {
			// A later reconciliation can confirm the same durable job.
			logging.From(ctx).WarnContext(ctx, "could not confirm job submission", "job_id", intent.JobID)
		}
	}
	return job, nil
}

func (s *Service) confirmStored(ctx context.Context, resource storage.Resource) error {
	for range 5 {
		switch resource.Status {
		case storage.ResourceStored, storage.ResourceProcessed:
			return nil
		case storage.ResourcePending:
			resource.Status = storage.ResourceStored
		default:
			return storage.ErrConflict
		}
		_, err := s.Resources.Update(ctx, resource, resource.ETag)
		if !errors.Is(err, storage.ErrConflict) {
			return err
		}
		resource, err = s.Resources.Get(ctx, resource.TenantID, resource.ResourceID)
		if err != nil {
			return err
		}
	}
	return storage.ErrConflict
}

// ReconcileSubmissions retries jobs whose original was committed before the
// request or service stopped. A partial upload waits for the client to retry.
func (s *Service) ReconcileSubmissions(ctx context.Context, logger *slog.Logger) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		err := s.Submissions.Visit(ctx, func(intent storage.JobSubmission) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			attempt, cancel := context.WithTimeout(logging.WithRequestID(ctx, intent.RequestID), 20*time.Second)
			defer cancel()
			if err := s.resumeSubmission(attempt, intent); err != nil && ctx.Err() == nil {
				logger.Warn("could not reconcile job submission", "tenant_id", intent.TenantID, "job_id", intent.JobID, "request_id", intent.RequestID)
			}
			return nil
		})
		if err != nil && ctx.Err() == nil {
			logger.Warn("could not scan pending job submissions")
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func (s *Service) resumeSubmission(ctx context.Context, intent storage.JobSubmission) error {
	if err := storage.ValidateTenantID(intent.TenantID); err != nil {
		return err
	}
	resource, err := s.Resources.Get(ctx, intent.TenantID, intent.ResourceID)
	if err != nil {
		return err
	}
	if resource.Status == storage.ResourcePending {
		info, err := s.Objects.Stat(ctx, s.RawContainer, resource.BlobPath)
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Size != resource.FileSize || info.Metadata["content_sha256"] != resource.ContentHash {
			return storage.ErrConflict
		}
	}
	if err := s.confirmStored(ctx, resource); err != nil {
		return err
	}
	_, err = s.submitJob(ctx, intent)
	return err
}

// OpenOriginal streams a committed original after looking it up in the tenant's catalog.
func (s *Service) OpenOriginal(ctx context.Context, tenant, id string) (storage.ObjectReader, error) {
	if err := storage.ValidateTenantID(tenant); err != nil {
		return storage.ObjectReader{}, err
	}
	resource, err := s.Resources.Get(ctx, tenant, id)
	if err != nil {
		return storage.ObjectReader{}, err
	}
	if resource.Status == storage.ResourcePending {
		return storage.ObjectReader{}, storage.ErrNotFound
	}
	return s.Objects.Get(ctx, s.RawContainer, resource.BlobPath)
}

// PublishVersion applies only the index owner's publication fields to the catalog.
func (s *Service) PublishVersion(ctx context.Context, tenant, id string, input IndexPublication) (storage.Resource, error) {
	if err := storage.ValidateTenantID(tenant); err != nil {
		return storage.Resource{}, err
	}
	if input.ETag == "" || input.ETag == "*" || input.IndexVersion == "" || len(input.IndexVersion) > 256 || input.IndexGeneration == "" || len(input.IndexGeneration) > 128 {
		return storage.Resource{}, storage.ErrInvalidArgument
	}
	current, err := s.Resources.Get(ctx, tenant, id)
	if err != nil {
		return storage.Resource{}, err
	}
	if current.ETag != input.ETag || current.ContentHash != input.ContentHash ||
		current.IndexGeneration > input.IndexGeneration ||
		(current.Status != storage.ResourceStored && current.Status != storage.ResourceProcessed) {
		return storage.Resource{}, storage.ErrConflict
	}
	current.Status = storage.ResourceProcessed
	current.IndexVersion, current.IndexGeneration = input.IndexVersion, input.IndexGeneration
	return s.Resources.Update(ctx, current, input.ETag)
}
