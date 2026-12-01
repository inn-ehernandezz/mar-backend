package documents

import (
	"net/http"

	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/inference"
	"mar-backend/internal/storage"
)

func FromConfig(cfg config.Config, objects storage.ObjectStore, resources storage.ResourceRepository, vectors storage.VectorStore) *Pipeline {
	embeddingURL := cfg.Inference.BGEM3URL
	var accelerator *inference.GPU
	if cfg.Inference.BGEM3CPUURL != "" {
		embeddingURL = cfg.Inference.BGEM3CPUURL
		accelerator = inference.NewGPU(cfg.Inference.BGEM3URL, 2)
	}
	pipeline := &Pipeline{
		VideoVision: cfg.Inference.Qwen3VisionURL != "",
		Objects:     objects, Resources: resources, Vectors: vectors,
		RawContainer: cfg.Blob.ContainerRaw, DerivedContainer: cfg.Blob.ContainerDerived,
		Collection: cfg.Qdrant.TextCollection, ModelRevision: cfg.Documents.ModelRevision,
		Extract: HTTPExtractor{
			URL: cfg.Documents.ExtractorURL, Client: &http.Client{},
			MaxResponseBytes: checkpointLimit,
		},
		Embed: HTTPEmbedder{
			URL: embeddingURL, Client: &http.Client{Timeout: cfg.Inference.RequestTimeout}, GPU: accelerator,
			MaxResponseBytes: cfg.Inference.MaxResponseBytes,
		},
	}
	if cfg.Qdrant.VisualCollectionVectorSize == visualVectorSize && cfg.Inference.Qwen3VisionURL != "" {
		pipeline.VisualCollection = cfg.Qdrant.VisualCollection
	}
	return pipeline
}
