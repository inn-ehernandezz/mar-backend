package ingestion

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"mar-backend/internal/platform/apierr"
	"mar-backend/internal/platform/ids"
	"mar-backend/internal/platform/logging"
	"mar-backend/internal/storage"
)

const (
	ResourcePrefix = "/internal/v1/resources"
	JobPrefix      = "/internal/v1/jobs"
)

// OwnerClient carries explicit tenant and correlation context to a private owner.
type OwnerClient struct {
	base string
	http *http.Client
}

func NewOwnerClient(base string) *OwnerClient {
	return &OwnerClient{
		base: strings.TrimRight(base, "/"),
		http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

func (c *OwnerClient) Ping(ctx context.Context) error {
	return c.json(ctx, http.MethodGet, "/health/ready", "", nil, &struct{}{})
}

func (c *OwnerClient) request(ctx context.Context, method, path, tenant string, input any) (*http.Response, error) {
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tenant != "" {
		req.Header.Set("X-Tenant-ID", tenant)
	}
	req.Header.Set("X-Request-ID", logging.RequestID(ctx))
	response, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, apierr.Unavailable("the owner service is unavailable")
	}
	if response.StatusCode == http.StatusOK {
		return response, nil
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 16<<10))
	switch response.StatusCode {
	case http.StatusNotFound:
		return nil, storage.ErrNotFound
	case http.StatusConflict:
		return nil, storage.ErrConflict
	case http.StatusBadRequest:
		return nil, storage.ErrInvalidArgument
	default:
		return nil, apierr.Unavailable("the owner service is unavailable")
	}
}

func (c *OwnerClient) json(ctx context.Context, method, path, tenant string, input, output any) error {
	response, err := c.request(ctx, method, path, tenant, input)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(output); err != nil {
		return fmt.Errorf("decode owner response: %w", err)
	}
	return nil
}

func validateTarget(tenant, id string) error {
	if err := storage.ValidateTenantID(tenant); err != nil {
		return err
	}
	if !ids.Valid(id) {
		return storage.ErrInvalidArgument
	}
	return nil
}

// JobClient implements workflow operations through the Jobs owner.
type JobClient struct{ *OwnerClient }

func (c JobClient) Get(ctx context.Context, tenant, id string) (storage.Job, error) {
	var job storage.Job
	if err := validateTarget(tenant, id); err != nil {
		return job, err
	}
	err := c.json(ctx, http.MethodGet, JobPrefix+"/"+id, tenant, nil, &job)
	return job, err
}

func (c JobClient) Submit(ctx context.Context, intent storage.JobSubmission) (storage.Job, error) {
	var job storage.Job
	if err := validateTarget(intent.TenantID, intent.JobID); err != nil {
		return job, err
	}
	err := c.json(ctx, http.MethodPost, JobPrefix, intent.TenantID, intent, &job)
	return job, err
}

type JobUpdate struct {
	Job  storage.Job `json:"job"`
	ETag string      `json:"etag"`
}

func (c JobClient) Update(ctx context.Context, job storage.Job, etag string) (storage.Job, error) {
	var result storage.Job
	if err := validateTarget(job.TenantID, job.JobID); err != nil {
		return result, err
	}
	err := c.json(ctx, http.MethodPut, JobPrefix+"/"+job.JobID, job.TenantID, JobUpdate{Job: job, ETag: etag}, &result)
	return result, err
}

type JobRetry struct {
	ETag   string `json:"etag"`
	Reason string `json:"reason"`
}

func (c JobClient) Retry(ctx context.Context, job storage.Job, reason string) error {
	if err := validateTarget(job.TenantID, job.JobID); err != nil {
		return err
	}
	return c.json(ctx, http.MethodPost, JobPrefix+"/"+job.JobID+"/retry", job.TenantID,
		JobRetry{ETag: job.ETag, Reason: reason}, &struct{}{})
}

// ResourceClient provides catalog access and streaming originals.
type ResourceClient struct{ *OwnerClient }

func (c ResourceClient) Get(ctx context.Context, tenant, id string) (storage.Resource, error) {
	var res storage.Resource
	if err := validateTarget(tenant, id); err != nil {
		return res, err
	}
	err := c.json(ctx, http.MethodGet, ResourcePrefix+"/"+id, tenant, nil, &res)
	return res, err
}

type IndexPublication struct {
	ETag            string `json:"etag"`
	ContentHash     string `json:"content_sha256"`
	IndexVersion    string `json:"index_version"`
	IndexGeneration string `json:"index_generation"`
}

func (c ResourceClient) Update(ctx context.Context, res storage.Resource, etag string) (storage.Resource, error) {
	var result storage.Resource
	if err := validateTarget(res.TenantID, res.ResourceID); err != nil {
		return result, err
	}
	err := c.json(ctx, http.MethodPut, ResourcePrefix+"/"+res.ResourceID+"/index", res.TenantID, IndexPublication{
		ETag: etag, ContentHash: res.ContentHash, IndexVersion: res.IndexVersion, IndexGeneration: res.IndexGeneration,
	}, &result)
	return result, err
}

func (c ResourceClient) OpenOriginal(ctx context.Context, tenant, id string) (storage.ObjectReader, error) {
	if err := validateTarget(tenant, id); err != nil {
		return storage.ObjectReader{}, err
	}
	res, err := c.request(ctx, http.MethodGet, ResourcePrefix+"/"+id+"/original", tenant, nil)
	if err != nil {
		return storage.ObjectReader{}, err
	}
	return storage.ObjectReader{
		Body: res.Body, Info: storage.ObjectInfo{Size: res.ContentLength, ContentType: res.Header.Get("Content-Type")},
	}, nil
}
