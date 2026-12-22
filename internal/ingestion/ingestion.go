// Package ingestion implements the upload and job lifecycle independently of Azure SDKs.
package ingestion

import (
	"context"
	"encoding/base64"
	"errors"
	"io"

	"mar-backend/internal/platform/ids"
	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

const jobType = "ingestion"
const documentJobType = "document_indexing"
const transcriptJobType = "transcript_indexing"
const imageJobType = "image_indexing"

var ErrUnsupportedIndexType = errors.New("unsupported format for indexing")

// Service owns resource ingestion and the durable job submission journal.
type Service struct {
	Objects           storage.ObjectStore
	Resources         storage.ResourceRepository
	Jobs              JobSubmitter
	Submissions       storage.SubmissionRepository
	RawContainer      string
	ProcessingEnabled bool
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
	if err := storage.ValidateTenantID(upload.TenantID); err != nil {
		return storage.Job{}, err
	}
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
	kind := jobType
	if s.ProcessingEnabled {
		if indexType := indexingJobType(resource.ContentType); indexType != "" {
			kind = indexType
		}
	}
	intent, err := s.saveSubmission(ctx, resource, jobID, upload.RequestID, kind)
	if err != nil {
		return storage.Job{}, err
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
		if err := s.confirmStored(ctx, resource); err != nil {
			return storage.Job{}, err
		}
	}
	return s.submitJob(ctx, intent)

}

// Index queues an existing original or a new logical attempt after a failed job.
func (s *Service) Index(ctx context.Context, tenant, resourceID, key, requestID string) (storage.Job, error) {
	if err := storage.ValidateTenantID(tenant); err != nil {
		return storage.Job{}, err
	}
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
	intent, err := s.saveSubmission(ctx, resource, jobID, requestID, kind)
	if err != nil {
		return storage.Job{}, err
	}
	return s.submitJob(ctx, intent)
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
