package storage

// Names of the payload fields stored alongside each vector. They are kept
// stable because they are part of the index contract: changing a name forces a
// reindex. The schema is versioned via PayloadSchemaVersion.
const (
	FieldTenantID         = "tenant_id"
	FieldResourceID       = "resource_id"
	FieldFragmentID       = "fragment_id"
	FieldJobID            = "job_id"
	FieldContentType      = "content_type"
	FieldOriginalBlobPath = "original_blob_path"
	FieldDerivedBlobPath  = "derived_blob_path"
	FieldPageNumber       = "page_number"
	FieldSection          = "section"
	FieldTimestampStart   = "timestamp_start" // Milliseconds from the start of the original.
	FieldTimestampEnd     = "timestamp_end"   // Milliseconds from the start of the original.
	FieldModelName        = "model_name"
	FieldModelVersion     = "model_version"
	FieldIndexVersion     = "index_version"
	FieldCreatedAt        = "created_at"
	FieldSchemaVersion    = "schema_version"
)

// PayloadSchemaVersion is the payload schema version. Every indexed point must
// include this field to be able to migrate the schema in the future.
const PayloadSchemaVersion = 1
