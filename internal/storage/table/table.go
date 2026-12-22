// Package table implements the storage.ResourceRepository and
// storage.JobRepository ports over Azure Table Storage. Locally it points to
// Azurite; in production to real Azure, without code changes (only
// configuration). All the aztables SDK dependency stays confined to this
// package.
//
// Data model:
//
//   - Resources table: PartitionKey = tenant_id, RowKey = resource_id.
//   - Jobs table: PartitionKey = tenant_id, RowKey = job_id.
//
// The `job` and `outbox` entities (outbox pattern, ADR 0006) will share the
// tenant partition in the jobs table, a requirement to use the
// intra-partition transactional batch. Dates are persisted as ISO-8601 strings
// in UTC (Edm.String), which avoids the range restrictions of Edm.DateTime
// and allows lexicographic filtering.
package table

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/data/aztables"

	"mar-backend/internal/storage"
)

// Default table names.
const (
	DefaultResourcesTable = "resources"
	DefaultJobsTable      = "jobs"
)

// defaultPageLimit is the default page size of the listings.
const defaultPageLimit = 100

// continuationSep separates the partition key and the row key in the
// continuation token. It is a control character that does not appear in
// identifiers.
const continuationSep = "\x1f"

// Config groups the connection parameters of the adapter.
type Config struct {
	// ConnectionString allows "UseDevelopmentStorage=true" (Azurite) or a
	// real Azure connection string.
	ConnectionString string
	// Endpoint, AccountName and AccountKey are used when there is no connection
	// string. Locally the Azurite endpoint includes the account, e.g.
	// http://localhost:10002/devstoreaccount1
	Endpoint    string
	AccountName string
	AccountKey  string

	// TableResources and TableJobs are the table names. If they are
	// empty the default values are applied.
	TableResources   string
	TableJobs        string
	TableSubmissions string

	RequestTimeout time.Duration
}

// Store holds the service client and builds the repositories.
type Store struct {
	service          *aztables.ServiceClient
	timeout          time.Duration
	resourcesTable   string
	jobsTable        string
	submissionsTable string
}

// New creates the Table Storage client from the configuration. It does not
// establish a connection (the SDK is lazy): an unavailable Table Storage does
// not prevent startup; it is reflected in the health check.
func New(cfg Config) (*Store, error) {
	var (
		service *aztables.ServiceClient
		err     error
	)

	switch {
	case strings.TrimSpace(cfg.ConnectionString) != "":
		service, err = aztables.NewServiceClientFromConnectionString(cfg.ConnectionString, nil)
	default:
		if cfg.Endpoint == "" || cfg.AccountName == "" || cfg.AccountKey == "" {
			return nil, fmt.Errorf("%w: incomplete Table Storage credentials",
				storage.ErrInvalidArgument)
		}
		var cred *aztables.SharedKeyCredential
		cred, err = aztables.NewSharedKeyCredential(cfg.AccountName, cfg.AccountKey)
		if err != nil {
			return nil, fmt.Errorf("table: shared key credential: %w", err)
		}
		service, err = aztables.NewServiceClientWithSharedKey(cfg.Endpoint, cred, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("table: create client: %w", err)
	}

	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	resourcesTable := cfg.TableResources
	if resourcesTable == "" {
		resourcesTable = DefaultResourcesTable
	}
	jobsTable := cfg.TableJobs
	if jobsTable == "" {
		jobsTable = DefaultJobsTable
	}

	return &Store{
		service:          service,
		timeout:          timeout,
		resourcesTable:   resourcesTable,
		jobsTable:        jobsTable,
		submissionsTable: cfg.TableSubmissions,
	}, nil
}

// Resources returns the resource repository.
func (s *Store) Resources() *ResourceRepository {
	return &ResourceRepository{client: s.service.NewClient(s.resourcesTable), timeout: s.timeout}
}

// Jobs returns the job repository.
func (s *Store) Jobs() *JobRepository {
	return &JobRepository{client: s.service.NewClient(s.jobsTable), timeout: s.timeout}
}

// EnsureSchema creates the tables if they do not exist. It is idempotent.
func (s *Store) EnsureSchema(ctx context.Context) error {
	return s.ensureTables(ctx, s.resourcesTable, s.jobsTable)
}

// EnsureResourceSchema prepares the catalog and its submission journal.
func (s *Store) EnsureResourceSchema(ctx context.Context) error {
	return s.ensureTables(ctx, s.resourcesTable, s.submissionsTable)
}

// EnsureJobSchema prepares the job and outbox table.
func (s *Store) EnsureJobSchema(ctx context.Context) error {
	return s.ensureTables(ctx, s.jobsTable)
}

func (s *Store) ensureTables(ctx context.Context, names ...string) error {
	c, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	for _, name := range names {
		if _, err := s.service.CreateTable(c, name, nil); err != nil {
			if isErrorCode(err, aztables.TableAlreadyExists) {
				continue
			}
			return fmt.Errorf("table: create table %q: %w", name, mapError(err))
		}
	}
	return nil
}

// Ping checks the availability of the tables service.
func (s *Store) Ping(ctx context.Context) error {
	c, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	if _, err := s.service.GetProperties(c, nil); err != nil {
		return fmt.Errorf("table: check service: %w", mapError(err))
	}
	return nil
}

// --- Resource repository ---

// ResourceRepository implements storage.ResourceRepository.
type ResourceRepository struct {
	client  *aztables.Client
	timeout time.Duration
}

var _ storage.ResourceRepository = (*ResourceRepository)(nil)

// resourceEntity is the persisted representation of a resource.
type resourceEntity struct {
	PartitionKey    string `json:"PartitionKey"`
	RowKey          string `json:"RowKey"`
	TenantID        string `json:"TenantID"`
	ResourceID      string `json:"ResourceID"`
	FileName        string `json:"FileName"`
	ContentType     string `json:"ContentType"`
	FileSize        int64  `json:"FileSize"`
	BlobPath        string `json:"BlobPath"`
	ContentHash     string `json:"ContentHash"`
	IndexVersion    string `json:"IndexVersion"`
	IndexGeneration string `json:"IndexGeneration,omitempty"`
	Status          string `json:"Status"`
	CreatedAt       string `json:"CreatedAt"`
	UpdatedAt       string `json:"UpdatedAt"`
	SchemaVersion   int32  `json:"SchemaVersion"`
}

// Create persists a new resource. If one with the same
// identifier already exists, it returns the existing one (idempotency on
// retries).
func (r *ResourceRepository) Create(ctx context.Context, res storage.Resource) (storage.Resource, error) {
	if err := res.Validate(); err != nil {
		return storage.Resource{}, err
	}

	now := time.Now().UTC()
	if res.CreatedAt.IsZero() {
		res.CreatedAt = now
	}
	res.UpdatedAt = now
	if res.SchemaVersion == 0 {
		res.SchemaVersion = storage.EntitySchemaVersion
	}

	body, err := json.Marshal(toResourceEntity(res))
	if err != nil {
		return storage.Resource{}, fmt.Errorf("table: serialize resource %s: %w", res.ResourceID, err)
	}

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	if _, err := r.client.AddEntity(c, body, nil); err != nil {
		if isErrorCode(err, aztables.EntityAlreadyExists) {
			return r.Get(ctx, res.TenantID, res.ResourceID)
		}
		return storage.Resource{}, fmt.Errorf("table: create resource %s: %w", res.ResourceID, mapError(err))
	}

	// It is re-read to return the ETag assigned by the service.
	return r.Get(ctx, res.TenantID, res.ResourceID)
}

// Get retrieves a resource by identifier and tenant.
func (r *ResourceRepository) Get(ctx context.Context, tenantID, resourceID string) (storage.Resource, error) {
	if tenantID == "" || resourceID == "" {
		return storage.Resource{}, fmt.Errorf("%w: tenant_id and resource_id required",
			storage.ErrInvalidArgument)
	}

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	resp, err := r.client.GetEntity(c, tenantID, resourceID, nil)
	if err != nil {
		return storage.Resource{}, fmt.Errorf("table: get resource %s: %w", resourceID, mapError(err))
	}

	res, err := fromResourceEntityBytes(resp.Value)
	if err != nil {
		return storage.Resource{}, err
	}
	res.ETag = string(resp.ETag)
	return res, nil
}

// Update updates a resource. ifMatch carries the ETag for optimistic
// concurrency; if empty the write is unconditional.
func (r *ResourceRepository) Update(ctx context.Context, res storage.Resource, ifMatch string) (storage.Resource, error) {
	if err := res.Validate(); err != nil {
		return storage.Resource{}, err
	}

	res.UpdatedAt = time.Now().UTC()
	if res.SchemaVersion == 0 {
		res.SchemaVersion = storage.EntitySchemaVersion
	}

	body, err := json.Marshal(toResourceEntity(res))
	if err != nil {
		return storage.Resource{}, fmt.Errorf("table: serialize resource %s: %w", res.ResourceID, err)
	}

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	if _, err := r.client.UpdateEntity(c, body, &aztables.UpdateEntityOptions{
		IfMatch:    etagOrWildcard(ifMatch),
		UpdateMode: aztables.UpdateModeReplace,
	}); err != nil {
		return storage.Resource{}, fmt.Errorf("table: update resource %s: %w", res.ResourceID, mapError(err))
	}

	return r.Get(ctx, res.TenantID, res.ResourceID)
}

// List enumerates the resources of a tenant in a paginated way.
func (r *ResourceRepository) List(ctx context.Context, q storage.ResourceQuery) (storage.ResourcePage, error) {
	if q.TenantID == "" {
		return storage.ResourcePage{}, fmt.Errorf("%w: tenant_id required", storage.ErrInvalidArgument)
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultPageLimit
	}
	filter := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(q.TenantID))
	opts := &aztables.ListEntitiesOptions{Filter: &filter, Top: ptr(limit)}
	applyContinuation(opts, q.Continuation)

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	page, err := r.client.NewListEntitiesPager(opts).NextPage(c)
	if err != nil {
		return storage.ResourcePage{}, fmt.Errorf("table: list resources: %w", mapError(err))
	}

	items := make([]storage.Resource, 0, len(page.Entities))
	for _, raw := range page.Entities {
		res, err := fromResourceEntityBytes(raw)
		if err != nil {
			return storage.ResourcePage{}, err
		}
		items = append(items, res)
	}

	return storage.ResourcePage{
		Items:        items,
		Continuation: encodeContinuation(page.NextPartitionKey, page.NextRowKey),
	}, nil
}

func toResourceEntity(res storage.Resource) resourceEntity {
	return resourceEntity{
		PartitionKey:    res.TenantID,
		RowKey:          res.ResourceID,
		TenantID:        res.TenantID,
		ResourceID:      res.ResourceID,
		FileName:        res.FileName,
		ContentType:     res.ContentType,
		FileSize:        res.FileSize,
		BlobPath:        res.BlobPath,
		ContentHash:     res.ContentHash,
		IndexVersion:    res.IndexVersion,
		IndexGeneration: res.IndexGeneration,
		Status:          string(res.Status),
		CreatedAt:       formatTime(res.CreatedAt),
		UpdatedAt:       formatTime(res.UpdatedAt),
		SchemaVersion:   int32(res.SchemaVersion),
	}
}

func fromResourceEntityBytes(raw []byte) (storage.Resource, error) {
	var e resourceEntity
	if err := json.Unmarshal(raw, &e); err != nil {
		return storage.Resource{}, fmt.Errorf("table: deserialize resource: %w", err)
	}

	createdAt, err := parseTime(e.CreatedAt)
	if err != nil {
		return storage.Resource{}, fmt.Errorf("table: invalid created_at in resource %s: %w", e.ResourceID, err)
	}
	updatedAt, err := parseTime(e.UpdatedAt)
	if err != nil {
		return storage.Resource{}, fmt.Errorf("table: invalid updated_at in resource %s: %w", e.ResourceID, err)
	}

	return storage.Resource{
		TenantID:        e.TenantID,
		ResourceID:      e.ResourceID,
		FileName:        e.FileName,
		ContentType:     e.ContentType,
		FileSize:        e.FileSize,
		BlobPath:        e.BlobPath,
		ContentHash:     e.ContentHash,
		IndexVersion:    e.IndexVersion,
		IndexGeneration: e.IndexGeneration,
		Status:          storage.ResourceStatus(e.Status),
		CreatedAt:       createdAt,
		UpdatedAt:       updatedAt,
		SchemaVersion:   int(e.SchemaVersion),
	}, nil
}

// --- Job repository ---

// JobRepository implements storage.JobRepository.
type JobRepository struct {
	client  *aztables.Client
	timeout time.Duration
}

var _ storage.JobRepository = (*JobRepository)(nil)

// jobEntity is the persisted representation of a job.
type jobEntity struct {
	PartitionKey  string `json:"PartitionKey"`
	RowKey        string `json:"RowKey"`
	TenantID      string `json:"TenantID"`
	JobID         string `json:"JobID"`
	ResourceID    string `json:"ResourceID"`
	JobType       string `json:"JobType"`
	Status        string `json:"Status"`
	Progress      int32  `json:"Progress"`
	Attempts      int32  `json:"Attempts"`
	Stage         string `json:"Stage"`
	Pipeline      string `json:"Pipeline"`
	ErrorStage    string `json:"ErrorStage"`
	CommitStarted bool   `json:"CommitStarted"`
	LeaseUntil    string `json:"LeaseUntil"`
	DispatchID    string `json:"DispatchID"`
	DispatchAt    string `json:"DispatchAt"`
	RequestID     string `json:"RequestID"`
	ErrorCode     string `json:"ErrorCode"`
	ErrorMessage  string `json:"ErrorMessage"`
	CreatedAt     string `json:"CreatedAt"`
	UpdatedAt     string `json:"UpdatedAt"`
	StartedAt     string `json:"StartedAt"`
	CompletedAt   string `json:"CompletedAt"`
	SchemaVersion int32  `json:"SchemaVersion"`
}

// Create persists a new job. If one with the same
// identifier already exists, it returns the existing one (idempotency on
// retries).
func (r *JobRepository) Create(ctx context.Context, job storage.Job) (storage.Job, error) {
	if err := job.Validate(); err != nil {
		return storage.Job{}, err
	}

	now := time.Now().UTC()
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	job.UpdatedAt = now
	if job.SchemaVersion == 0 {
		job.SchemaVersion = storage.EntitySchemaVersion
	}

	body, err := json.Marshal(toJobEntity(job))
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: serialize job %s: %w", job.JobID, err)
	}

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	if _, err := r.client.AddEntity(c, body, nil); err != nil {
		if isErrorCode(err, aztables.EntityAlreadyExists) {
			return r.Get(ctx, job.TenantID, job.JobID)
		}
		return storage.Job{}, fmt.Errorf("table: create job %s: %w", job.JobID, mapError(err))
	}

	return r.Get(ctx, job.TenantID, job.JobID)
}

// Get retrieves a job by identifier and tenant.
func (r *JobRepository) Get(ctx context.Context, tenantID, jobID string) (storage.Job, error) {
	job, _, err := r.get(ctx, tenantID, jobID)
	return job, err
}

// get is the internal variant that also returns the ETag.
func (r *JobRepository) get(ctx context.Context, tenantID, jobID string) (storage.Job, string, error) {
	if tenantID == "" || jobID == "" {
		return storage.Job{}, "", fmt.Errorf("%w: tenant_id and job_id required", storage.ErrInvalidArgument)
	}

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	resp, err := r.client.GetEntity(c, tenantID, jobID, nil)
	if err != nil {
		return storage.Job{}, "", fmt.Errorf("table: get job %s: %w", jobID, mapError(err))
	}

	job, err := fromJobEntityBytes(resp.Value)
	if err != nil {
		return storage.Job{}, "", err
	}
	job.ETag = string(resp.ETag)
	return job, job.ETag, nil
}

// Update updates a job validating the state transition and applying
// optimistic concurrency via ifMatch. If ifMatch is empty the write
// is unconditional.
func (r *JobRepository) Update(ctx context.Context, job storage.Job, ifMatch string) (storage.Job, error) {
	if err := job.Validate(); err != nil {
		return storage.Job{}, err
	}

	// The current state is read to validate the transition. The ETag keeps
	// protecting the write against concurrent changes.
	current, _, err := r.get(ctx, job.TenantID, job.JobID)
	if err != nil {
		return storage.Job{}, err
	}
	if err := storage.ValidateJobTransition(current.Status, job.Status); err != nil {
		return storage.Job{}, err
	}

	job.UpdatedAt = time.Now().UTC()
	if job.SchemaVersion == 0 {
		job.SchemaVersion = storage.EntitySchemaVersion
	}

	body, err := json.Marshal(toJobEntity(job))
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: serialize job %s: %w", job.JobID, err)
	}

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	if _, err := r.client.UpdateEntity(c, body, &aztables.UpdateEntityOptions{
		IfMatch:    etagOrWildcard(ifMatch),
		UpdateMode: aztables.UpdateModeReplace,
	}); err != nil {
		return storage.Job{}, fmt.Errorf("table: update job %s: %w", job.JobID, mapError(err))
	}

	return r.Get(ctx, job.TenantID, job.JobID)
}

// List enumerates the jobs of a tenant in a paginated way, with optional
// filters by resource and state.
func (r *JobRepository) List(ctx context.Context, q storage.JobQuery) (storage.JobPage, error) {
	if q.TenantID == "" {
		return storage.JobPage{}, fmt.Errorf("%w: tenant_id required", storage.ErrInvalidArgument)
	}

	filter := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(q.TenantID))
	conditions := []string{filter, "JobType ne ''"}

	if q.ResourceID != "" {
		conditions = append(conditions, fmt.Sprintf("ResourceID eq '%s'", escapeOData(q.ResourceID)))
	}
	if q.Status != "" {
		conditions = append(conditions, fmt.Sprintf("Status eq '%s'", escapeOData(string(q.Status))))
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultPageLimit
	}
	filter = strings.Join(conditions, " and ")
	opts := &aztables.ListEntitiesOptions{Filter: &filter, Top: ptr(limit)}
	applyContinuation(opts, q.Continuation)

	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	page, err := r.client.NewListEntitiesPager(opts).NextPage(c)
	if err != nil {
		return storage.JobPage{}, fmt.Errorf("table: list jobs: %w", mapError(err))
	}

	items := make([]storage.Job, 0, len(page.Entities))
	for _, raw := range page.Entities {
		job, err := fromJobEntityBytes(raw)
		if err != nil {
			return storage.JobPage{}, err
		}
		if job.JobID == "" {
			continue // outbox rows have no JobID
		}
		items = append(items, job)
	}

	return storage.JobPage{
		Items:        items,
		Continuation: encodeContinuation(page.NextPartitionKey, page.NextRowKey),
	}, nil
}

func toJobEntity(job storage.Job) jobEntity {
	return jobEntity{
		PartitionKey:  job.TenantID,
		RowKey:        job.JobID,
		TenantID:      job.TenantID,
		JobID:         job.JobID,
		ResourceID:    job.ResourceID,
		JobType:       job.JobType,
		Status:        string(job.Status),
		Progress:      job.Progress,
		Attempts:      job.Attempts,
		Stage:         job.Stage,
		Pipeline:      job.Pipeline,
		ErrorStage:    job.ErrorStage,
		CommitStarted: job.CommitStarted,
		LeaseUntil:    formatSortableTime(job.LeaseUntil),
		DispatchID:    job.DispatchID,
		DispatchAt:    formatSortableTime(job.DispatchAt),
		RequestID:     job.RequestID,
		ErrorCode:     job.ErrorCode,
		ErrorMessage:  job.ErrorMessage,
		CreatedAt:     formatTime(job.CreatedAt),
		UpdatedAt:     formatTime(job.UpdatedAt),
		StartedAt:     formatTimePtr(job.StartedAt),
		CompletedAt:   formatTimePtr(job.CompletedAt),
		SchemaVersion: int32(job.SchemaVersion),
	}
}

func fromJobEntityBytes(raw []byte) (storage.Job, error) {
	var e jobEntity
	if err := json.Unmarshal(raw, &e); err != nil {
		return storage.Job{}, fmt.Errorf("table: deserialize job: %w", err)
	}

	createdAt, err := parseTime(e.CreatedAt)
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: invalid created_at in job %s: %w", e.JobID, err)
	}
	updatedAt, err := parseTime(e.UpdatedAt)
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: invalid updated_at in job %s: %w", e.JobID, err)
	}
	startedAt, err := parseTimePtr(e.StartedAt)
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: invalid started_at in job %s: %w", e.JobID, err)
	}
	completedAt, err := parseTimePtr(e.CompletedAt)
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: invalid completed_at in job %s: %w", e.JobID, err)
	}

	leaseUntil, err := parseTimePtr(e.LeaseUntil)
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: invalid lease: %w", err)
	}

	dispatchAt, err := parseTimePtr(e.DispatchAt)
	if err != nil {
		return storage.Job{}, fmt.Errorf("table: invalid dispatch: %w", err)
	}

	return storage.Job{
		TenantID:      e.TenantID,
		JobID:         e.JobID,
		ResourceID:    e.ResourceID,
		JobType:       e.JobType,
		Status:        storage.JobStatus(e.Status),
		Progress:      e.Progress,
		Attempts:      e.Attempts,
		Stage:         e.Stage,
		Pipeline:      e.Pipeline,
		ErrorStage:    e.ErrorStage,
		CommitStarted: e.CommitStarted,
		LeaseUntil:    leaseUntil,
		DispatchID:    e.DispatchID,
		DispatchAt:    dispatchAt,
		RequestID:     e.RequestID,
		ErrorCode:     e.ErrorCode,
		ErrorMessage:  e.ErrorMessage,
		CreatedAt:     createdAt,
		UpdatedAt:     updatedAt,
		StartedAt:     startedAt,
		CompletedAt:   completedAt,
		SchemaVersion: int(e.SchemaVersion),
	}, nil
}

// --- Shared utilities ---

// formatTime serializes a date as ISO-8601 in UTC. A zero date is
// serialized as an empty string.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func formatTimePtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return formatTime(*t)
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

func parseTimePtr(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := parseTime(s)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// etagOrWildcard converts a textual ETag into the value expected by the SDK.
// An empty ETag is translated into "*", which accepts any version
// (unconditional write).
func etagOrWildcard(ifMatch string) *azcore.ETag {
	trimmed := strings.TrimSpace(ifMatch)
	if trimmed == "" {
		trimmed = "*"
	}
	etag := azcore.ETag(trimmed)
	return &etag
}

// escapeOData neutralizes single quotes in an OData filter literal.
func escapeOData(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}

// applyContinuation translates the opaque continuation token of the port into
// the SDK continuation keys.
func applyContinuation(opts *aztables.ListEntitiesOptions, continuation string) {
	if continuation == "" {
		return
	}
	partitionKey, rowKey := decodeContinuation(continuation)
	if partitionKey != "" {
		opts.NextPartitionKey = &partitionKey
	}
	if rowKey != "" {
		opts.NextRowKey = &rowKey
	}
}

func encodeContinuation(partitionKey, rowKey *string) string {
	pk := ""
	if partitionKey != nil {
		pk = *partitionKey
	}
	rk := ""
	if rowKey != nil {
		rk = *rowKey
	}
	if pk == "" && rk == "" {
		return ""
	}
	return pk + continuationSep + rk
}

func decodeContinuation(continuation string) (partitionKey, rowKey string) {
	if continuation == "" {
		return "", ""
	}
	parts := strings.SplitN(continuation, continuationSep, 2)
	if len(parts) != 2 {
		return "", continuation
	}
	return parts[0], parts[1]
}

// mapError translates the SDK errors into the domain errors of the storage
// package.
func mapError(err error) error {
	if err == nil {
		return nil
	}

	var respErr *azcore.ResponseError
	if errors.As(err, &respErr) {
		switch respErr.ErrorCode {
		case string(aztables.EntityNotFound),
			string(aztables.TableNotFound),
			string(aztables.ResourceNotFound):
			return fmt.Errorf("%w: %v", storage.ErrNotFound, err)
		case string(aztables.UpdateConditionNotSatisfied),
			string(aztables.EntityAlreadyExists):
			return fmt.Errorf("%w: %v", storage.ErrConflict, err)
		}

		switch respErr.StatusCode {
		case http.StatusNotFound:
			return fmt.Errorf("%w: %v", storage.ErrNotFound, err)
		case http.StatusConflict, http.StatusPreconditionFailed:
			return fmt.Errorf("%w: %v", storage.ErrConflict, err)
		}
	}

	return err
}

func isErrorCode(err error, code aztables.TableErrorCode) bool {
	var respErr *azcore.ResponseError
	if !errors.As(err, &respErr) {
		return false
	}
	return respErr.ErrorCode == string(code)
}

func ptr[T any](v T) *T {
	return &v
}
