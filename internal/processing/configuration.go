package processing

import (
	"net/http"

	"mar-backend/internal/platform/accelerator"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/storage"
)

func FromConfig(cfg config.Config, objects storage.ObjectStore, resources storage.ResourceIndexAccess, vectors storage.TenantVectorStore) *Pipeline {
	embeddingURL := cfg.Inference.BGEM3URL
	var accel *accelerator.GPU
	if cfg.Inference.BGEM3CPUURL != "" {
		embeddingURL = cfg.Inference.BGEM3CPUURL
		accel = accelerator.NewGPU(cfg.Inference.BGEM3URL, 2)
	}
	pipeline := &Pipeline{
		VideoVision: cfg.Inference.Qwen3VisionURL != "",
		Objects:     objects, Resources: resources, Vectors: vectors,
		RawContainer: cfg.Blob.ContainerRaw, DerivedContainer: cfg.Blob.ContainerDerived,
		Collection: cfg.Qdrant.TextCollection, ModelRevision: cfg.Processing.ModelRevision,
		Extract: HTTPExtractor{
			URL:              cfg.Processing.ExtractorURL,
			DocumentURL:      cfg.Processing.DocumentExtractorURL,
			ImageURL:         cfg.Processing.ImageExtractorURL,
			AudioURL:         cfg.Processing.AudioExtractorURL,
			VideoURL:         cfg.Processing.VideoExtractorURL,
			Client:           &http.Client{},
			MaxResponseBytes: checkpointLimit,
		},
		Embed: HTTPEmbedder{
			URL: embeddingURL, Client: &http.Client{Timeout: cfg.Inference.RequestTimeout}, GPU: accel,
			MaxResponseBytes: cfg.Inference.MaxResponseBytes,
		},
	}
	if cfg.Qdrant.VisualCollectionVectorSize == visualVectorSize && cfg.Inference.Qwen3VisionURL != "" {
		pipeline.VisualCollection = cfg.Qdrant.VisualCollection
	}
	if cfg.Processing.IndexURL != "" {
		pipeline.Index = NewIndexClient(cfg.Processing.IndexURL)
	}
	return pipeline
}
