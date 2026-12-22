package storage

import "context"

// JobSubmission is the immutable intent to start a job for a stored original.
type JobSubmission struct {
	TenantID   string `json:"tenant_id"`
	JobID      string `json:"job_id"`
	ResourceID string `json:"resource_id"`
	JobType    string `json:"job_type"`
	Pipeline   string `json:"pipeline"`
	RequestID  string `json:"request_id"`
}

// SubmissionRepository is the resource owner's journal of unconfirmed jobs.
type SubmissionRepository interface {
	Save(context.Context, JobSubmission) (JobSubmission, error)
	Confirm(context.Context, JobSubmission) error
	Visit(context.Context, func(JobSubmission) error) error
}
