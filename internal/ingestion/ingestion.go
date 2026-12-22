// Package ingestion implements the upload and job lifecycle independently of Azure SDKs.
package ingestion

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"mar-backend/internal/platform/ids"
	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

const jobType = "ingestion"
const documentJobType = "document_indexing"
const transcriptJobType = "transcript_indexing"
const imageJobType = "image_indexing"

var ErrUnsupportedIndexType = errors.New("unsupported format for indexing")

type Service struct {
	Objects           storage.ObjectStore
	Resources         storage.ResourceRepository
	Jobs              storage.IngestionJobs
	RawContainer      string
	WakeRelay         func()
	ProcessingEnabled bool
	Processing        *processing.Pipeline
}

type Upload struct {
	TenantID    string
	Key         string
	RequestID   string
	FileName    string
	ContentType string
	Size        int64
	SHA256      string
	Body        io.Reader
}

func (s *Service) Submit(ctx context.Context, upload Upload) (storage.Job, error) {
	resourceID := storage.DeterministicPointID("mar-resource", upload.TenantID, upload.Key)
	jobID := storage.DeterministicPointID("mar-ingestion", upload.TenantID, upload.Key)
	tenantPath := base64.RawURLEncoding.EncodeToString([]byte(upload.TenantID))
	resource, err := s.Resources.Create(ctx, storage.Resource{
		TenantID: upload.TenantID, ResourceID: resourceID, FileName: upload.FileName,
		ContentType: upload.ContentType, FileSize: upload.Size, ContentHash: upload.SHA256,
		BlobPath: "tenants/" + tenantPath + "/" + resourceID + "/original", Status: storage.ResourcePending,
	})
	if err != nil {
		return storage.Job{}, err
	}
	if resource.FileName != upload.FileName || resource.ContentType != upload.ContentType ||
		resource.FileSize != upload.Size || resource.ContentHash != upload.SHA256 {
		return storage.Job{}, storage.ErrConflict
	}
	if job, err := s.Jobs.Get(ctx, upload.TenantID, jobID); !errors.Is(err, storage.ErrNotFound) {
		return job, err
	}

	if resource.Status == storage.ResourcePending {
		_, err = s.Objects.Put(ctx, storage.PutObjectInput{
			Container: s.RawContainer, Name: resource.BlobPath, Body: upload.Body,
			ContentType: upload.ContentType, Size: upload.Size, ContentHash: upload.SHA256, IfNoneMatch: true,
		})
		if errors.Is(err, storage.ErrPreconditionFailed) {
			// A concurrent upload or a previous request may already have committed the Blob.
			var info storage.ObjectInfo
			info, err = s.Objects.Stat(ctx, s.RawContainer, resource.BlobPath)
			if err == nil && (info.Size != upload.Size || info.Metadata["content_sha256"] != upload.SHA256) {
				return storage.Job{}, storage.ErrConflict
			}
		}
		if err != nil {
			return storage.Job{}, err
		}
		resource.Status = storage.ResourceStored
		if _, err = s.Resources.Update(ctx, resource, resource.ETag); err != nil {
			if !errors.Is(err, storage.ErrConflict) {
				return storage.Job{}, err
			}
			latest, err := s.Resources.Get(ctx, resource.TenantID, resource.ResourceID)
			if err != nil {
				return storage.Job{}, err
			}
			if latest.Status != storage.ResourceStored {
				return storage.Job{}, storage.ErrConflict
			}
		}
	}

	kind := jobType
	if s.ProcessingEnabled {
		if indexType := indexingJobType(resource.ContentType); indexType != "" {
			kind = indexType
		}
	}
	return s.queueResource(ctx, resource, jobID, upload.RequestID, kind)
}

// Index queues an existing original or a new logical attempt after a failed job.
func (s *Service) Index(ctx context.Context, tenant, resourceID, key, requestID string) (storage.Job, error) {
	resource, err := s.Resources.Get(ctx, tenant, resourceID)
	if err != nil {
		return storage.Job{}, err
	}
	kind := indexingJobType(resource.ContentType)
	if kind == "" {
		return storage.Job{}, ErrUnsupportedIndexType
	}
	if resource.Status != storage.ResourceStored && resource.Status != storage.ResourceProcessed {
		return storage.Job{}, storage.ErrConflict
	}
	namespace := "mar-document"
	if kind == transcriptJobType {
		namespace = "mar-transcript"
	} else if kind == imageJobType {
		namespace = "mar-image"
	}
	jobID := storage.DeterministicPointID(namespace, tenant, resourceID, key)
	return s.queueResource(ctx, resource, jobID, requestID, kind)
}

func indexingJobType(contentType string) string {
	if processing.MediaPipeline(contentType) != "" {
		return transcriptJobType
	}
	if processing.SupportedImage(contentType) {
		return imageJobType
	}
	if processing.Supported(contentType) {
		return documentJobType
	}
	return ""
}

func (s *Service) queueResource(ctx context.Context, resource storage.Resource, jobID, requestID, kind string) (storage.Job, error) {
	job := storage.Job{
		TenantID: resource.TenantID, JobID: jobID, ResourceID: resource.ResourceID, JobType: kind,
		Status: storage.JobQueued, Stage: "queued", RequestID: requestID,
	}
	if kind == transcriptJobType {
		job.Pipeline = processing.MediaPipeline(resource.ContentType)
	} else if kind == imageJobType {
		job.Pipeline = "image"
	}
	job, err := s.enqueue(ctx, job, 1, time.Now(), "")
	if errors.Is(err, storage.ErrConflict) {
		job, err = s.Jobs.Get(ctx, resource.TenantID, jobID)
	}
	return job, err
}

func (s *Service) Cancel(ctx context.Context, tenant, id string) (storage.Job, error) {
	for range 5 {
		job, err := s.Jobs.Get(ctx, tenant, id)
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
		job, err = s.Jobs.Update(ctx, job, job.ETag)
		if !errors.Is(err, storage.ErrConflict) && !errors.Is(err, storage.ErrInvalidTransition) {
			return job, err
		}
	}
	return storage.Job{}, storage.ErrConflict
}

// Event is the v1 message sent to the ingestion queue.
type Event struct {
	Version    int    `json:"schema_version"`
	TenantID   string `json:"tenant_id"`
	JobID      string `json:"job_id"`
	ResourceID string `json:"resource_id"`
	RequestID  string `json:"request_id"`
	Attempt    int32  `json:"attempt"`
}

func (e Event) Valid() bool {
	return e.Version == 1 && storage.ValidateTenantID(e.TenantID) == nil && ids.Valid(e.JobID) &&
		ids.Valid(e.ResourceID) && e.Attempt > 0 && e.Attempt <= maxAttempts
}

func jobRoute(job storage.Job) storage.OutboxRoute {
	switch {
	case job.JobType == documentJobType:
		return storage.OutboxDocuments
	case job.JobType == imageJobType:
		return storage.OutboxImages
	case job.JobType == transcriptJobType && job.Pipeline == "audio":
		return storage.OutboxAudio
	case job.JobType == transcriptJobType && job.Pipeline == "video":
		return storage.OutboxVideo
	default:
		return ""
	}
}

func (s *Service) enqueue(ctx context.Context, job storage.Job, attempt int32, available time.Time, suffix string) (storage.Job, error) {
	body, err := json.Marshal(Event{
		Version: 1, TenantID: job.TenantID, JobID: job.JobID,
		ResourceID: job.ResourceID, RequestID: job.RequestID, Attempt: attempt,
	})
	if err != nil {
		return storage.Job{}, err
	}
	result, err := s.Jobs.Enqueue(ctx, job, storage.OutboxEntry{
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
