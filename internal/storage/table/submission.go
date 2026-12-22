package table

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/data/aztables"

	"mar-backend/internal/storage"
)

type submissionRepository struct {
	client  *aztables.Client
	timeout time.Duration
}

type submissionEntity struct {
	PartitionKey string
	RowKey       string
	ResourceID   string
	JobType      string
	Pipeline     string
	RequestID    string
}

func (e submissionEntity) intent() storage.JobSubmission {
	return storage.JobSubmission{
		TenantID: e.PartitionKey, JobID: e.RowKey, ResourceID: e.ResourceID,
		JobType: e.JobType, Pipeline: e.Pipeline, RequestID: e.RequestID,
	}
}

// Submissions returns the resource owner's durable job submission journal.
func (s *Store) Submissions() storage.SubmissionRepository {
	return &submissionRepository{client: s.service.NewClient(s.submissionsTable), timeout: s.timeout}
}

func (r *submissionRepository) Save(ctx context.Context, intent storage.JobSubmission) (storage.JobSubmission, error) {
	if err := storage.ValidateTenantID(intent.TenantID); err != nil {
		return storage.JobSubmission{}, err
	}
	raw, err := json.Marshal(submissionEntity{
		PartitionKey: intent.TenantID, RowKey: intent.JobID, ResourceID: intent.ResourceID,
		JobType: intent.JobType, Pipeline: intent.Pipeline, RequestID: intent.RequestID,
	})
	if err != nil {
		return storage.JobSubmission{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	for range 5 {
		_, err = r.client.AddEntity(ctx, raw, nil)
		if !errors.Is(mapError(err), storage.ErrConflict) {
			return intent, mapError(err)
		}
		existing, err := r.client.GetEntity(ctx, intent.TenantID, intent.JobID, nil)
		if errors.Is(mapError(err), storage.ErrNotFound) {
			continue // A concurrent request confirmed the job after the insert conflicted.
		}
		if err != nil {
			return storage.JobSubmission{}, mapError(err)
		}
		var entity submissionEntity
		if err := json.Unmarshal(existing.Value, &entity); err != nil {
			return storage.JobSubmission{}, err
		}
		if entity.ResourceID != intent.ResourceID {
			return storage.JobSubmission{}, storage.ErrConflict
		}
		return entity.intent(), nil
	}
	return storage.JobSubmission{}, storage.ErrConflict
}

func (r *submissionRepository) Confirm(ctx context.Context, intent storage.JobSubmission) error {
	if err := storage.ValidateTenantID(intent.TenantID); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	_, err := r.client.DeleteEntity(ctx, intent.TenantID, intent.JobID, nil)
	if errors.Is(mapError(err), storage.ErrNotFound) {
		return nil
	}
	return mapError(err)
}

func (r *submissionRepository) Visit(ctx context.Context, visit func(storage.JobSubmission) error) error {
	pager := r.client.NewListEntitiesPager(nil)
	for pager.More() {
		query, cancel := context.WithTimeout(ctx, r.timeout)
		page, err := pager.NextPage(query)
		cancel()
		if err != nil {
			return mapError(err)
		}
		for _, raw := range page.Entities {
			var entity submissionEntity
			if err := json.Unmarshal(raw, &entity); err != nil {
				return err
			}
			if err := visit(entity.intent()); err != nil {
				return err
			}
		}
	}
	return nil
}
