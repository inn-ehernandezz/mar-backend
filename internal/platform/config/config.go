// Package config loads and validates the service configuration from environment
// variables. The configuration is validated at startup: a misconfigured
// service must not reach the point of accepting traffic.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Supported environments.
const (
	EnvDevelopment = "development"
	EnvTest        = "test"
	EnvProduction  = "production"
)

const envPrefix = "MAR_"

// Public credentials of the Azurite emulator, documented by Microsoft for
// the local environment. They are not secrets and must not be used outside it.
const (
	azuriteAccountName = "devstoreaccount1"
	azuriteAccountKey  = "Eby8vdM02xNOcqFlqUwJPLlmEtlCDXJ1OUzFT50uSRZ6IFsuFq2UVErCz4I6tq/K1SZFPTOtr/KBHBeksoGMGw=="
)

// Config is the complete service configuration.
type Config struct {
	Env          string
	ServiceName  string
	ResourcesURL string
	JobsURL      string
	RAGURL       string

	Server     ServerConfig
	Log        LogConfig
	Tenancy    TenancyConfig
	Qdrant     QdrantConfig
	Blob       BlobConfig
	Table      TableConfig
	Bus        BusConfig
	Inference  InferenceConfig
	Processing ProcessingConfig
}

// ServerConfig groups the HTTP server parameters.
type ServerConfig struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
	RequestTimeout    time.Duration
	MaxBodyBytes      int64
}

// LogConfig groups the structured logging parameters.
type LogConfig struct {
	Level  string
	Format string
}

// TenancyConfig defines how the tenant is resolved. It is an extension point:
// today it is resolved by header; once the corporate authentication
// requirements are defined, the implementation will be replaced.
type TenancyConfig struct {
	Header        string
	RequireHeader bool
	DevTenant     string
}

// QdrantConfig describes the connection and the vector collections.
type QdrantConfig struct {
	URL    string
	APIKey string
	UseTLS bool

	TextCollection           string
	TextCollectionVectorSize int

	VisualCollection           string
	VisualCollectionVectorSize int

	ConnectTimeout time.Duration
	RequestTimeout time.Duration
}

// BlobConfig describes Azure Blob Storage and its containers.
type BlobConfig struct {
	ConnectionString string
	Endpoint         string
	AccountName      string
	AccountKey       string

	ContainerRaw         string
	ContainerDerived     string
	ContainerFrames      string
	ContainerTranscripts string

	RequestTimeout time.Duration
}

// TableConfig describes Azure Table Storage and the jobs table.
type TableConfig struct {
	ConnectionString string
	Endpoint         string
	AccountName      string
	AccountKey       string

	// TableResources and TableJobs are the Table Storage tables. The jobs table
	// will also host the `outbox` entities in the same partition, a
	// requirement of the outbox pattern (see ADR 0002 and ADR 0006).
	TableResources   string
	TableJobs        string
	TableSubmissions string

	RequestTimeout time.Duration
}

// BusConfig describes Azure Service Bus.
type BusConfig struct {
	ConnectionString   string
	Enabled            bool
	QueueIngestion     string
	QueueDocuments     string
	QueueImages        string
	QueueAudio         string
	QueueVideo         string
	WorkerRoute        string
	QueueEmbedding     string
	QueueIndexing      string
	TopicNotifications string
	MaxConcurrent      int
}

type ProcessingConfig struct {
	Enabled              bool
	IndexURL             string
	ExtractorURL         string
	DocumentExtractorURL string
	ImageExtractorURL    string
	AudioExtractorURL    string
	VideoExtractorURL    string
	ModelRevision        string
}

// InferenceConfig describes the endpoints of the inference engines.
// The names are logical: changing engines does not affect the business logic.
type InferenceConfig struct {
	// MockEnabled enables development adapters. Never in production.
	MockEnabled bool

	Qwen3URL         string
	Qwen3GPUURL      string
	Qwen3Model       string
	Qwen3APIKey      string
	Qwen3VisionURL   string
	BGEM3URL         string
	BGEM3CPUURL      string
	RerankerURL      string
	RerankerGPUURL   string
	RerankerModel    string
	RerankerAPIKey   string
	WhisperURL       string
	CosmosEmbed1URL  string
	RequestTimeout   time.Duration
	MaxResponseBytes int64
}

// Load builds the configuration from the environment and validates it.
func Load() (Config, error) {
	cfg := defaults()

	cfg.Env = getString("MAR_ENV", cfg.Env)
	cfg.ServiceName = getString("MAR_SERVICE_NAME", cfg.ServiceName)

	cfg.Server.Addr = getString("MAR_HTTP_ADDR", cfg.Server.Addr)
	cfg.Server.ReadHeaderTimeout = getDuration("MAR_HTTP_READ_HEADER_TIMEOUT", cfg.Server.ReadHeaderTimeout)
	cfg.Server.ReadTimeout = getDuration("MAR_HTTP_READ_TIMEOUT", cfg.Server.ReadTimeout)
	cfg.Server.WriteTimeout = getDuration("MAR_HTTP_WRITE_TIMEOUT", cfg.Server.WriteTimeout)
	cfg.Server.IdleTimeout = getDuration("MAR_HTTP_IDLE_TIMEOUT", cfg.Server.IdleTimeout)
	cfg.Server.ShutdownTimeout = getDuration("MAR_HTTP_SHUTDOWN_TIMEOUT", cfg.Server.ShutdownTimeout)
	cfg.Server.RequestTimeout = getDuration("MAR_HTTP_REQUEST_TIMEOUT", cfg.Server.RequestTimeout)
	cfg.Server.MaxBodyBytes = getInt64("MAR_HTTP_MAX_BODY_BYTES", cfg.Server.MaxBodyBytes)

	cfg.Log.Level = getString("MAR_LOG_LEVEL", cfg.Log.Level)
	cfg.Log.Format = getString("MAR_LOG_FORMAT", cfg.Log.Format)

	cfg.Tenancy.Header = getString("MAR_TENANT_HEADER", cfg.Tenancy.Header)
	cfg.Tenancy.RequireHeader = getBool("MAR_TENANT_REQUIRE_HEADER", cfg.Tenancy.RequireHeader)
	cfg.Tenancy.DevTenant = getString("MAR_TENANT_DEV_TENANT", cfg.Tenancy.DevTenant)

	cfg.Qdrant.URL = getString("MAR_QDRANT_URL", cfg.Qdrant.URL)
	cfg.Qdrant.APIKey = getString("MAR_QDRANT_API_KEY", cfg.Qdrant.APIKey)
	cfg.Qdrant.UseTLS = getBool("MAR_QDRANT_USE_TLS", cfg.Qdrant.UseTLS)
	cfg.Qdrant.TextCollection = getString("MAR_QDRANT_TEXT_COLLECTION", cfg.Qdrant.TextCollection)
	cfg.Qdrant.TextCollectionVectorSize = getInt("MAR_QDRANT_TEXT_VECTOR_SIZE", cfg.Qdrant.TextCollectionVectorSize)
	cfg.Qdrant.VisualCollection = getString("MAR_QDRANT_VISUAL_COLLECTION", cfg.Qdrant.VisualCollection)
	cfg.Qdrant.VisualCollectionVectorSize = getInt("MAR_QDRANT_VISUAL_VECTOR_SIZE", cfg.Qdrant.VisualCollectionVectorSize)
	cfg.Qdrant.ConnectTimeout = getDuration("MAR_QDRANT_CONNECT_TIMEOUT", cfg.Qdrant.ConnectTimeout)
	cfg.Qdrant.RequestTimeout = getDuration("MAR_QDRANT_REQUEST_TIMEOUT", cfg.Qdrant.RequestTimeout)

	cfg.Blob.ConnectionString = getString("MAR_BLOB_CONNECTION_STRING", cfg.Blob.ConnectionString)
	cfg.Blob.Endpoint = getString("MAR_BLOB_ENDPOINT", cfg.Blob.Endpoint)
	cfg.Blob.AccountName = getString("MAR_BLOB_ACCOUNT_NAME", cfg.Blob.AccountName)
	cfg.Blob.AccountKey = getString("MAR_BLOB_ACCOUNT_KEY", cfg.Blob.AccountKey)
	cfg.Blob.ContainerRaw = getString("MAR_BLOB_CONTAINER_RAW", cfg.Blob.ContainerRaw)
	cfg.Blob.ContainerDerived = getString("MAR_BLOB_CONTAINER_DERIVED", cfg.Blob.ContainerDerived)
	cfg.Blob.ContainerFrames = getString("MAR_BLOB_CONTAINER_FRAMES", cfg.Blob.ContainerFrames)
	cfg.Blob.ContainerTranscripts = getString("MAR_BLOB_CONTAINER_TRANSCRIPTS", cfg.Blob.ContainerTranscripts)
	cfg.Blob.RequestTimeout = getDuration("MAR_BLOB_REQUEST_TIMEOUT", cfg.Blob.RequestTimeout)

	cfg.Table.ConnectionString = getString("MAR_TABLE_CONNECTION_STRING", cfg.Table.ConnectionString)
	cfg.Table.Endpoint = getString("MAR_TABLE_ENDPOINT", cfg.Table.Endpoint)
	cfg.Table.AccountName = getString("MAR_TABLE_ACCOUNT_NAME", cfg.Table.AccountName)
	cfg.Table.AccountKey = getString("MAR_TABLE_ACCOUNT_KEY", cfg.Table.AccountKey)
	cfg.Table.TableResources = getString("MAR_TABLE_RESOURCES", cfg.Table.TableResources)
	cfg.Table.TableJobs = getString("MAR_TABLE_JOBS", cfg.Table.TableJobs)
	cfg.Table.RequestTimeout = getDuration("MAR_TABLE_REQUEST_TIMEOUT", cfg.Table.RequestTimeout)

	cfg.Bus.ConnectionString = getString("MAR_SERVICEBUS_CONNECTION_STRING", cfg.Bus.ConnectionString)
	cfg.Bus.Enabled = getBool("MAR_SERVICEBUS_ENABLED", cfg.Bus.Enabled)
	cfg.Bus.QueueIngestion = getString("MAR_SERVICEBUS_QUEUE_INGESTION", cfg.Bus.QueueIngestion)
	cfg.Bus.QueueDocuments = getString("MAR_SERVICEBUS_QUEUE_DOCUMENTS", "")
	cfg.Bus.QueueImages = getString("MAR_SERVICEBUS_QUEUE_IMAGES", "")
	cfg.Bus.QueueAudio = getString("MAR_SERVICEBUS_QUEUE_AUDIO", "")
	cfg.Bus.QueueVideo = getString("MAR_SERVICEBUS_QUEUE_VIDEO", "")
	cfg.Bus.WorkerRoute = getString("MAR_WORKER_ROUTE", "")
	cfg.Bus.QueueEmbedding = getString("MAR_SERVICEBUS_QUEUE_EMBEDDING", cfg.Bus.QueueEmbedding)
	cfg.Bus.QueueIndexing = getString("MAR_SERVICEBUS_QUEUE_INDEXING", cfg.Bus.QueueIndexing)
	cfg.Bus.TopicNotifications = getString("MAR_SERVICEBUS_TOPIC_NOTIFICATIONS", cfg.Bus.TopicNotifications)
	cfg.Bus.MaxConcurrent = getInt("MAR_SERVICEBUS_MAX_CONCURRENT", cfg.Bus.MaxConcurrent)

	cfg.ResourcesURL = getString("MAR_RESOURCES_URL", "")
	cfg.JobsURL = getString("MAR_JOBS_URL", "")
	cfg.RAGURL = getString("MAR_RAG_URL", "")
	cfg.Table.TableSubmissions = getString("MAR_TABLE_SUBMISSIONS", cfg.Table.TableSubmissions)

	cfg.Processing.Enabled = getBool("MAR_PROCESSING_ENABLED", cfg.Processing.Enabled)
	cfg.Processing.IndexURL = getString("MAR_INDEX_URL", "")
	cfg.Processing.ExtractorURL = getString("MAR_PROCESSING_EXTRACTOR_URL", cfg.Processing.ExtractorURL)
	cfg.Processing.DocumentExtractorURL = getString("MAR_PROCESSING_DOCUMENT_EXTRACTOR_URL", "")
	cfg.Processing.ImageExtractorURL = getString("MAR_PROCESSING_IMAGE_EXTRACTOR_URL", "")
	cfg.Processing.AudioExtractorURL = getString("MAR_PROCESSING_AUDIO_EXTRACTOR_URL", "")
	cfg.Processing.VideoExtractorURL = getString("MAR_PROCESSING_VIDEO_EXTRACTOR_URL", "")
	cfg.Processing.ModelRevision = getString("MAR_MODEL_BGE_M3_REVISION", cfg.Processing.ModelRevision)
	cfg.Inference.MockEnabled = getBool("MAR_INFERENCE_MOCK_ENABLED", cfg.Inference.MockEnabled)
	cfg.Inference.Qwen3URL = getString("MAR_MODEL_QWEN3_URL", cfg.Inference.Qwen3URL)
	cfg.Inference.Qwen3GPUURL = getString("MAR_MODEL_QWEN3_GPU_URL", cfg.Inference.Qwen3GPUURL)
	cfg.Inference.Qwen3Model = getString("MAR_MODEL_QWEN3_NAME", cfg.Inference.Qwen3Model)
	cfg.Inference.Qwen3APIKey = getString("MAR_MODEL_QWEN3_API_KEY", cfg.Inference.Qwen3APIKey)
	cfg.Inference.Qwen3VisionURL = getString("MAR_MODEL_QWEN3_VL_URL", cfg.Inference.Qwen3VisionURL)
	cfg.Inference.BGEM3URL = getString("MAR_MODEL_BGE_M3_URL", cfg.Inference.BGEM3URL)
	cfg.Inference.BGEM3CPUURL = getString("MAR_MODEL_BGE_M3_CPU_URL", cfg.Inference.BGEM3CPUURL)
	cfg.Inference.RerankerURL = getString("MAR_MODEL_RERANKER_URL", cfg.Inference.RerankerURL)
	cfg.Inference.RerankerGPUURL = getString("MAR_MODEL_RERANKER_GPU_URL", cfg.Inference.RerankerGPUURL)
	cfg.Inference.RerankerModel = getString("MAR_MODEL_RERANKER_NAME", cfg.Inference.RerankerModel)
	cfg.Inference.RerankerAPIKey = getString("MAR_MODEL_RERANKER_API_KEY", cfg.Inference.RerankerAPIKey)
	cfg.Inference.WhisperURL = getString("MAR_MODEL_WHISPER_URL", cfg.Inference.WhisperURL)
	cfg.Inference.CosmosEmbed1URL = getString("MAR_MODEL_COSMOS_EMBED1_URL", cfg.Inference.CosmosEmbed1URL)
	cfg.Inference.RequestTimeout = getDuration("MAR_MODEL_REQUEST_TIMEOUT", cfg.Inference.RequestTimeout)
	cfg.Inference.MaxResponseBytes = getInt64("MAR_MODEL_MAX_RESPONSE_BYTES", cfg.Inference.MaxResponseBytes)

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func defaults() Config {
	return Config{
		Env:         EnvDevelopment,
		ServiceName: "mar",
		Server: ServerConfig{
			Addr:              "0.0.0.0:8080",
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       120 * time.Second,
			ShutdownTimeout:   20 * time.Second,
			RequestTimeout:    30 * time.Second,
			MaxBodyBytes:      100 << 20, // 100 MiB
		},
		Log: LogConfig{Level: "info", Format: "json"},
		Tenancy: TenancyConfig{
			Header:        "X-Tenant-ID",
			RequireHeader: true,
		},
		Qdrant: QdrantConfig{
			URL:                      "http://localhost:6334",
			TextCollection:           "text_embeddings",
			TextCollectionVectorSize: 1024, // BGE-M3 (confirmed)
			VisualCollection:         "visual_embeddings",
			ConnectTimeout:           5 * time.Second,
			RequestTimeout:           30 * time.Second,
		},
		Blob: BlobConfig{
			Endpoint:             "http://localhost:10000/devstoreaccount1",
			AccountName:          azuriteAccountName,
			AccountKey:           azuriteAccountKey,
			ContainerRaw:         "raw",
			ContainerDerived:     "derived",
			ContainerFrames:      "frames",
			ContainerTranscripts: "transcripts",
			RequestTimeout:       30 * time.Second,
		},
		Table: TableConfig{
			Endpoint:         "http://localhost:10002/devstoreaccount1",
			AccountName:      azuriteAccountName,
			AccountKey:       azuriteAccountKey,
			TableResources:   "resources",
			TableJobs:        "jobs",
			TableSubmissions: "resourcesubmissions",
			RequestTimeout:   10 * time.Second,
		},
		Bus: BusConfig{
			QueueIngestion: "ingestion",
			QueueEmbedding: "embedding",
			QueueIndexing:  "indexing",
			MaxConcurrent:  1,
		},
		Inference: InferenceConfig{
			Qwen3Model:       "Qwen/Qwen3-1.7B",
			RerankerModel:    "BAAI/bge-reranker-v2-m3",
			RequestTimeout:   120 * time.Second,
			MaxResponseBytes: 8 << 20,
		},
	}
}

// Validate checks the coherence of the configuration. It returns all the
// problems found, not just the first one.
func (c Config) Validate() error {
	var errs []error

	switch c.Env {
	case EnvDevelopment, EnvTest, EnvProduction:
	default:
		errs = append(errs, fmt.Errorf("MAR_ENV must be %q, %q or %q; received value: %q",
			EnvDevelopment, EnvTest, EnvProduction, c.Env))
	}
	if strings.TrimSpace(c.ServiceName) == "" {
		errs = append(errs, errors.New("MAR_SERVICE_NAME must not be empty"))
	}

	// Server.
	if strings.TrimSpace(c.Server.Addr) == "" {
		errs = append(errs, errors.New("MAR_HTTP_ADDR must not be empty"))
	}
	errs = append(errs, requirePositiveDuration("MAR_HTTP_READ_HEADER_TIMEOUT", c.Server.ReadHeaderTimeout))
	errs = append(errs, requirePositiveDuration("MAR_HTTP_READ_TIMEOUT", c.Server.ReadTimeout))
	errs = append(errs, requirePositiveDuration("MAR_HTTP_WRITE_TIMEOUT", c.Server.WriteTimeout))
	errs = append(errs, requirePositiveDuration("MAR_HTTP_IDLE_TIMEOUT", c.Server.IdleTimeout))
	errs = append(errs, requirePositiveDuration("MAR_HTTP_SHUTDOWN_TIMEOUT", c.Server.ShutdownTimeout))
	errs = append(errs, requirePositiveDuration("MAR_HTTP_REQUEST_TIMEOUT", c.Server.RequestTimeout))
	if c.Server.MaxBodyBytes <= 0 {
		errs = append(errs, errors.New("MAR_HTTP_MAX_BODY_BYTES must be greater than zero"))
	}

	// Log.
	switch strings.ToLower(c.Log.Level) {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("invalid MAR_LOG_LEVEL: %q", c.Log.Level))
	}
	switch strings.ToLower(c.Log.Format) {
	case "json", "text":
	default:
		errs = append(errs, fmt.Errorf("invalid MAR_LOG_FORMAT: %q", c.Log.Format))
	}

	// Tenancy.
	if strings.TrimSpace(c.Tenancy.Header) == "" {
		errs = append(errs, errors.New("MAR_TENANT_HEADER must not be empty"))
	}
	if c.Tenancy.DevTenant != "" && c.IsProduction() {
		errs = append(errs, errors.New(
			"MAR_TENANT_DEV_TENANT is not allowed in production: it would be an unauthenticated identity mechanism"))
	}

	// Qdrant.
	if strings.TrimSpace(c.Qdrant.URL) == "" {
		errs = append(errs, errors.New("MAR_QDRANT_URL must not be empty"))
	}
	if strings.TrimSpace(c.Qdrant.TextCollection) == "" {
		errs = append(errs, errors.New("MAR_QDRANT_TEXT_COLLECTION must not be empty"))
	}
	if strings.TrimSpace(c.Qdrant.VisualCollection) == "" {
		errs = append(errs, errors.New("MAR_QDRANT_VISUAL_COLLECTION must not be empty"))
	}
	if c.Qdrant.TextCollectionVectorSize <= 0 {
		errs = append(errs, errors.New(
			"MAR_QDRANT_TEXT_VECTOR_SIZE must be greater than zero; it is confirmed when deploying the embeddings engine"))
	}

	// Blob.
	if !c.Blob.HasCredentials() {
		errs = append(errs, errors.New(
			"Azure Blob requires MAR_BLOB_CONNECTION_STRING or MAR_BLOB_ENDPOINT together with MAR_BLOB_ACCOUNT_NAME and MAR_BLOB_ACCOUNT_KEY"))
	}
	for name, value := range map[string]string{
		"MAR_BLOB_CONTAINER_RAW":         c.Blob.ContainerRaw,
		"MAR_BLOB_CONTAINER_DERIVED":     c.Blob.ContainerDerived,
		"MAR_BLOB_CONTAINER_FRAMES":      c.Blob.ContainerFrames,
		"MAR_BLOB_CONTAINER_TRANSCRIPTS": c.Blob.ContainerTranscripts,
	} {
		if strings.TrimSpace(value) == "" {
			errs = append(errs, fmt.Errorf("%s must not be empty", name))
		}
	}

	// Table.
	if !c.Table.HasCredentials() {
		errs = append(errs, errors.New(
			"Azure Table requires MAR_TABLE_CONNECTION_STRING or MAR_TABLE_ENDPOINT together with MAR_TABLE_ACCOUNT_NAME and MAR_TABLE_ACCOUNT_KEY"))
	}
	if strings.TrimSpace(c.Table.TableResources) == "" {
		errs = append(errs, errors.New("MAR_TABLE_RESOURCES must not be empty"))
	}
	if strings.TrimSpace(c.Table.TableJobs) == "" {
		errs = append(errs, errors.New("MAR_TABLE_JOBS must not be empty"))
	}

	if name := c.Table.TableSubmissions; strings.EqualFold(name, c.Table.TableResources) || strings.EqualFold(name, c.Table.TableJobs) {
		errs = append(errs, errors.New("MAR_TABLE_SUBMISSIONS must use a separate table"))
	}

	// Local destinations are not allowed in production: they would indicate that
	// the service points to emulators (Azurite) or to the machine itself.
	if c.IsProduction() {
		for _, target := range []struct{ name, value string }{
			{"MAR_QDRANT_URL", c.Qdrant.URL},
			{"MAR_BLOB_ENDPOINT", firstNonEmpty(c.Blob.ConnectionString, c.Blob.Endpoint)},
			{"MAR_TABLE_ENDPOINT", firstNonEmpty(c.Table.ConnectionString, c.Table.Endpoint)},
		} {
			if looksLocalEndpoint(target.value) {
				errs = append(errs, fmt.Errorf(
					"%s points to a local destination (%q), not allowed in production",
					target.name, target.value))
			}
		}
	}

	for _, endpoint := range []struct{ name, value string }{
		{"MAR_RESOURCES_URL", c.ResourcesURL}, {"MAR_JOBS_URL", c.JobsURL}, {"MAR_RAG_URL", c.RAGURL},
	} {
		if endpoint.value != "" {
			if err := validateModelBaseURL(endpoint.name, endpoint.value); err != nil {
				errs = append(errs, err)
			}
			if c.IsProduction() {
				errs = append(errs, fmt.Errorf("%s requires authenticated service transport before production use", endpoint.name))
			}
		}
	}

	// Service Bus.
	if c.Bus.Enabled {
		if strings.TrimSpace(c.Bus.ConnectionString) == "" {
			errs = append(errs, errors.New("MAR_SERVICEBUS_CONNECTION_STRING is required if MAR_SERVICEBUS_ENABLED=true"))
		}
		if strings.TrimSpace(c.Bus.QueueIngestion) == "" {
			errs = append(errs, errors.New("MAR_SERVICEBUS_QUEUE_INGESTION is required if MAR_SERVICEBUS_ENABLED=true"))
		}
		if c.Bus.MaxConcurrent <= 0 {
			errs = append(errs, errors.New("MAR_SERVICEBUS_MAX_CONCURRENT must be greater than zero"))
		}
		queues := make(map[string]bool)
		for _, queue := range []string{c.Bus.QueueIngestion, c.Bus.QueueDocuments, c.Bus.QueueImages, c.Bus.QueueAudio, c.Bus.QueueVideo} {
			if queue == "" {
				continue
			}
			key := strings.ToLower(queue)
			if queues[key] {
				errs = append(errs, errors.New("Service Bus queue names must be distinct"))
				break
			}
			queues[key] = true
		}
		switch c.Bus.WorkerRoute {
		case "":
		case "documents":
			if !c.Processing.Enabled || c.Bus.QueueDocuments == "" || c.Processing.DocumentExtractorURL == "" {
				errs = append(errs, errors.New("the documents worker requires processing, a documents queue and a document extractor URL"))
			}
		case "images":
			if !c.Processing.Enabled || c.Bus.QueueImages == "" || c.Processing.ImageExtractorURL == "" {
				errs = append(errs, errors.New("the images worker requires processing, an images queue and an image extractor URL"))
			}
		case "audio":
			if !c.Processing.Enabled || c.Bus.QueueAudio == "" || c.Processing.AudioExtractorURL == "" {
				errs = append(errs, errors.New("the audio worker requires processing, an audio queue and an audio extractor URL"))
			}
		case "video":
			if !c.Processing.Enabled || c.Bus.QueueVideo == "" || c.Processing.VideoExtractorURL == "" {
				errs = append(errs, errors.New("the video worker requires processing, a video queue and a video extractor URL"))
			}
		default:
			errs = append(errs, errors.New("MAR_WORKER_ROUTE must be empty, documents, images, audio or video"))
		}
	}

	// Inference.
	if c.Processing.IndexURL != "" && !c.Processing.Enabled {
		errs = append(errs, errors.New("MAR_INDEX_URL requires MAR_PROCESSING_ENABLED=true"))
	}
	if c.Processing.Enabled {
		endpoints := map[string]string{
			"MAR_PROCESSING_EXTRACTOR_URL": c.Processing.ExtractorURL,
			"MAR_MODEL_BGE_M3_URL":         c.Inference.BGEM3URL,
		}
		for name, value := range map[string]string{
			"MAR_INDEX_URL":                         c.Processing.IndexURL,
			"MAR_PROCESSING_DOCUMENT_EXTRACTOR_URL": c.Processing.DocumentExtractorURL,
			"MAR_PROCESSING_IMAGE_EXTRACTOR_URL":    c.Processing.ImageExtractorURL,
			"MAR_PROCESSING_AUDIO_EXTRACTOR_URL":    c.Processing.AudioExtractorURL,
			"MAR_PROCESSING_VIDEO_EXTRACTOR_URL":    c.Processing.VideoExtractorURL,
		} {
			if value != "" {
				endpoints[name] = value
			}
		}
		for name, value := range endpoints {
			u, err := url.Parse(value)
			if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				errs = append(errs, fmt.Errorf("%s must be an HTTP or HTTPS base URL", name))
			}
		}
		if len(c.Processing.ModelRevision) != 40 || strings.ContainsFunc(c.Processing.ModelRevision, func(r rune) bool {
			return !strings.ContainsRune("0123456789abcdef", r)
		}) {
			errs = append(errs, errors.New("MAR_MODEL_BGE_M3_REVISION must be the 40-character SHA of the weights"))
		}
		if c.Qdrant.TextCollectionVectorSize != 1024 {
			errs = append(errs, errors.New("BGE-M3 requires MAR_QDRANT_TEXT_VECTOR_SIZE=1024"))
		}
	}
	if c.Inference.MockEnabled && c.IsProduction() {
		errs = append(errs, errors.New(
			"MAR_INFERENCE_MOCK_ENABLED is not allowed in production: the results would be fictitious"))
	}
	for name, value := range map[string]string{
		"MAR_MODEL_QWEN3_VL_URL":      c.Inference.Qwen3VisionURL,
		"MAR_MODEL_BGE_M3_URL":        c.Inference.BGEM3URL,
		"MAR_MODEL_WHISPER_URL":       c.Inference.WhisperURL,
		"MAR_MODEL_COSMOS_EMBED1_URL": c.Inference.CosmosEmbed1URL,
	} {
		if err := validateOptionalURL(name, value); err != nil {
			errs = append(errs, err)
		}
	}
	for _, model := range []struct{ env, endpoint, name string }{
		{"MAR_MODEL_QWEN3", c.Inference.Qwen3URL, c.Inference.Qwen3Model},
		{"MAR_MODEL_RERANKER", c.Inference.RerankerURL, c.Inference.RerankerModel},
	} {
		if model.endpoint == "" {
			continue
		}
		if err := validateModelBaseURL(model.env+"_URL", model.endpoint); err != nil {
			errs = append(errs, err)
		}
		if model.name == "" {
			errs = append(errs, fmt.Errorf("%s_NAME must not be empty if the server is configured", model.env))
		}
	}
	for _, alternate := range []struct{ env, endpoint, base string }{
		{"MAR_MODEL_QWEN3_GPU_URL", c.Inference.Qwen3GPUURL, c.Inference.Qwen3URL},
		{"MAR_MODEL_RERANKER_GPU_URL", c.Inference.RerankerGPUURL, c.Inference.RerankerURL},
		{"MAR_MODEL_BGE_M3_CPU_URL", c.Inference.BGEM3CPUURL, c.Inference.BGEM3URL},
	} {
		if alternate.endpoint == "" {
			continue
		}
		if err := validateModelBaseURL(alternate.env, alternate.endpoint); err != nil {
			errs = append(errs, err)
		}
		if alternate.base == "" {
			errs = append(errs, fmt.Errorf("%s requires the main endpoint of the model", alternate.env))
		}
	}
	errs = append(errs, requirePositiveDuration("MAR_MODEL_REQUEST_TIMEOUT", c.Inference.RequestTimeout))
	if c.Inference.MaxResponseBytes <= 0 {
		errs = append(errs, errors.New("MAR_MODEL_MAX_RESPONSE_BYTES must be greater than zero"))
	}

	if len(errs) == 0 {
		return nil
	}
	return errors.Join(errs...)
}

// IsProduction reports whether the service runs in production.
func (c Config) IsProduction() bool { return c.Env == EnvProduction }

// UsesMockInference reports whether development inference adapters are used.
func (c Config) UsesMockInference() bool { return c.Inference.MockEnabled }

// HasCredentials reports whether there is enough data to authenticate to Blob.
func (b BlobConfig) HasCredentials() bool {
	if strings.TrimSpace(b.ConnectionString) != "" {
		return true
	}
	return strings.TrimSpace(b.Endpoint) != "" &&
		strings.TrimSpace(b.AccountName) != "" &&
		strings.TrimSpace(b.AccountKey) != ""
}

// HasCredentials reports whether there is enough data to authenticate to Table.
func (t TableConfig) HasCredentials() bool {
	if strings.TrimSpace(t.ConnectionString) != "" {
		return true
	}
	return strings.TrimSpace(t.Endpoint) != "" &&
		strings.TrimSpace(t.AccountName) != "" &&
		strings.TrimSpace(t.AccountKey) != ""
}

// SafeSummary returns a summary of the configuration suitable for logs:
// without keys, secrets or connection strings.
func (c Config) SafeSummary() map[string]any {
	configured := func(v string) bool { return strings.TrimSpace(v) != "" }
	return map[string]any{
		"env":                      c.Env,
		"service_name":             c.ServiceName,
		"http_addr":                c.Server.Addr,
		"log_level":                c.Log.Level,
		"tenant_header":            c.Tenancy.Header,
		"qdrant_url":               c.Qdrant.URL,
		"qdrant_text_collection":   c.Qdrant.TextCollection,
		"qdrant_visual_collection": c.Qdrant.VisualCollection,
		"table_resources":          c.Table.TableResources,
		"table_jobs":               c.Table.TableJobs,
		"servicebus_enabled":       c.Bus.Enabled,
		"inference_mock_enabled":   c.Inference.MockEnabled,
		"blob_endpoint":            c.Blob.Endpoint,
		"models_configured": map[string]bool{
			"qwen3":         configured(c.Inference.Qwen3URL),
			"qwen3_vl":      configured(c.Inference.Qwen3VisionURL),
			"bge_m3":        configured(c.Inference.BGEM3URL),
			"reranker":      configured(c.Inference.RerankerURL),
			"whisper":       configured(c.Inference.WhisperURL),
			"cosmos_embed1": configured(c.Inference.CosmosEmbed1URL),
		},
	}
}

// --- environment read utilities ---

func getString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	return def
}

func getBool(key string, def bool) bool {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return v
}

func getInt(key string, def int) int {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return v
}

func getInt64(key string, def int64) int64 {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return def
	}
	return v
}

func getDuration(key string, def time.Duration) time.Duration {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	v, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return v
}

func requirePositiveDuration(name string, value time.Duration) error {
	if value <= 0 {
		return fmt.Errorf("%s must be greater than zero", name)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// looksLocalEndpoint detects local or emulator destinations.
func looksLocalEndpoint(value string) bool {
	v := strings.ToLower(value)
	for _, marker := range []string{"localhost", "127.0.0.1", "0.0.0.0", "::1"} {
		if strings.Contains(v, marker) {
			return true
		}
	}
	return false
}

func validateModelBaseURL(name, value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return fmt.Errorf("%s must be an HTTP or HTTPS base URL", name)
	}
	return nil
}

func validateOptionalURL(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if _, err := url.ParseRequestURI(value); err != nil {
		return fmt.Errorf("%s is not a valid URL: %w", name, err)
	}
	return nil
}
