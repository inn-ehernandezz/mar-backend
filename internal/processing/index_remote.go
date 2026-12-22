package processing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"mar-backend/internal/platform/logging"
	"mar-backend/internal/storage"
)

const IndexPrefix = "/internal/v1/index"

const indexResponseLimit = 4 << 20

// Report results include source metadata for each fragment in the bounded checkpoint.
const reportResponseLimit = checkpointLimit + maxFragments*2048

type IndexCommand struct {
	JobID      string `json:"job_id"`
	ResourceID string `json:"resource_id"`
	Attempt    int32  `json:"attempt"`
}

type IndexSearch struct {
	Query       string `json:"query"`
	ResourceID  string `json:"resource_id"`
	Limit       int    `json:"limit"`
	WithContext bool   `json:"with_context"`
}

type IndexClient struct {
	url    string
	client *http.Client
}

func NewIndexClient(url string) *IndexClient {
	return &IndexClient{url: strings.TrimRight(url, "/"), client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *IndexClient) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+"/health/ready", nil)
	if err != nil {
		return err
	}
	return requestJSON(c.client.Do, req, 16<<10, &struct{}{})
}

func (c *IndexClient) Search(ctx context.Context, tenant string, input IndexSearch) ([]Result, error) {
	var output struct {
		Results []Result `json:"results"`
	}
	err := c.post(ctx, tenant, "/search", input, &output, indexResponseLimit)
	return output.Results, err
}

// IndexReport identifies a report in the requested tenant.
type IndexReport struct {
	ResourceID string `json:"resource_id"`
}

// ReportFragments retrieves ordered evidence from the published report.
func (c *IndexClient) ReportFragments(ctx context.Context, tenant, resourceID string) ([]Result, error) {
	var output struct {
		Results []Result `json:"results"`
	}
	err := c.post(ctx, tenant, "/report", IndexReport{ResourceID: resourceID}, &output, reportResponseLimit)
	return output.Results, err
}

func (c *IndexClient) post(ctx context.Context, tenant, path string, input, output any, limit int64) error {
	if err := storage.ValidateTenantID(tenant); err != nil {
		return err
	}
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+IndexPrefix+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tenant-ID", tenant)
	req.Header.Set("X-Request-ID", logging.RequestID(ctx))
	if err := requestJSON(c.client.Do, req, limit, output); err != nil {
		var remote *RemoteError
		if errors.As(err, &remote) && remote.Code != "" {
			return &Failure{Code: remote.Code, Permanent: remote.Permanent, Err: err}
		}
		return failed("index_unavailable", err)
	}
	return nil
}

// RunJob extracts locally and delegates vector writes and publication when the index service is configured.
func (p *Pipeline) RunJob(ctx context.Context, job storage.Job, resource storage.Resource, stage func(string, int32) error) error {
	if p.Index == nil {
		return p.Run(ctx, resource, stage)
	}
	if err := p.Prepare(ctx, resource, stage); err != nil {
		return err
	}
	ctx = logging.WithRequestID(ctx, job.RequestID)
	command := IndexCommand{JobID: job.JobID, ResourceID: job.ResourceID, Attempt: job.Attempts}
	if err := stage("embedding", 25); err != nil {
		return err
	}
	if err := p.Index.post(ctx, job.TenantID, "/stage", command, &struct{}{}, indexResponseLimit); err != nil {
		return err
	}
	if err := stage("publishing", 95); err != nil {
		return err
	}
	return p.Index.post(ctx, job.TenantID, "/publish", command, &struct{}{}, indexResponseLimit)
}

// StageIndex builds the full version from the immutable extraction checkpoint.
func (p *Pipeline) StageIndex(ctx context.Context, job storage.Job, resource storage.Resource) error {
	if err := validateIndexTarget(job, resource); err != nil {
		return err
	}
	version, _ := p.extraction(resource)
	var fragments []Fragment
	ready, err := readCheckpoint(ctx, p.Objects, p.DerivedContainer, checkpointRoot(resource, version)+"/fragments.json", &fragments)
	if err != nil {
		return failed("extraction_checkpoint", err)
	}
	if !ready {
		return failed("extraction_checkpoint_missing", storage.ErrNotFound)
	}
	if err := validateFragments(fragments, MediaPipeline(resource.ContentType) != ""); err != nil {
		return failed("extraction_checkpoint", err)
	}
	if err := p.writeIndex(ctx, resource, version, fragments, func(string, int32) error { return ctx.Err() }); err != nil {
		return err
	}
	var receipt bool
	if err := writeCheckpoint(ctx, p.Objects, p.DerivedContainer, p.receiptPath(job, resource, version), true, &receipt); err != nil {
		return failed("index_receipt_unavailable", err)
	}
	return nil
}

// PublishIndex requires a completed write for the same attempt and a current job grant.
func (p *Pipeline) PublishIndex(ctx context.Context, job storage.Job, resource storage.Resource, authorize func(context.Context) error) error {
	if err := validateIndexTarget(job, resource); err != nil {
		return err
	}
	version, _ := p.extraction(resource)
	var confirmed bool
	found, err := readCheckpoint(ctx, p.Objects, p.DerivedContainer, p.receiptPath(job, resource, version), &confirmed)
	if err != nil {
		return failed("index_receipt_unavailable", err)
	}
	if !found || !confirmed {
		return failed("index_receipt_missing", storage.ErrNotFound)
	}
	generation := job.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000000Z") + "/" + job.JobID
	return p.publish(ctx, resource, p.indexVersion(version), generation, authorize)
}

func validateIndexTarget(job storage.Job, resource storage.Resource) error {
	if err := storage.ValidateTenantID(job.TenantID); err != nil {
		return err
	}
	if job.TenantID != resource.TenantID {
		return storage.ErrTenantMismatch
	}
	if job.ResourceID != resource.ResourceID {
		return storage.ErrConflict
	}
	return nil
}

func (p *Pipeline) receiptPath(job storage.Job, resource storage.Resource, version string) string {
	return fmt.Sprintf("%s/%s/ready-%s-%d.json", checkpointRoot(resource, version), p.ModelRevision, job.JobID, job.Attempts)
}
