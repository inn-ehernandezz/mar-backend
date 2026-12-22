package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/platform/storefactory"
	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
	"mar-backend/internal/storage/blob"
	"mar-backend/internal/storage/qdrant"
	"mar-backend/internal/storage/table"
)

// dependencies groups the storage adapters built from the configuration.
// It is the binary's composition root: it builds the concrete implementations
// of the storage ports and injects them into the HTTP layer. No business
// module knows these concrete types.
type dependencies struct {
	Blob   *blob.Store
	Table  *table.Store
	Qdrant storage.TenantVectorStore
}

// buildDependencies creates only the adapters needed by the selected role.
func buildDependencies(cfg config.Config, role string, checks *health.Registry) (*dependencies, error) {
	deps := &dependencies{}
	var err error
	if role != "jobs" {
		deps.Blob, err = storefactory.NewBlob(cfg)
		if err != nil {
			return nil, err
		}
		checks.Register(health.Check{Name: "blob", Fn: deps.Blob.Ping})
	}
	if role == "jobs" || role == "resources" || cfg.JobsURL == "" {
		deps.Table, err = storefactory.NewTable(cfg)
		if err != nil {
			return nil, err
		}
		checks.Register(health.Check{Name: "table", Fn: deps.Table.Ping})
	}
	if role == "jobs" || role == "resources" {
		return deps, nil
	}
	if cfg.Processing.IndexURL != "" {
		checks.Register(health.Check{Name: "index", Fn: processing.NewIndexClient(cfg.Processing.IndexURL).Ping})
		return deps, nil
	}
	raw, err := qdrant.New(qdrant.Config{
		URL:            cfg.Qdrant.URL,
		APIKey:         cfg.Qdrant.APIKey,
		UseTLS:         cfg.Qdrant.UseTLS,
		RequestTimeout: cfg.Qdrant.RequestTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("vector storage: %w", err)
	}

	deps.Qdrant = storage.NewTenantStore(raw)
	checks.Register(health.Check{Name: "qdrant", Fn: deps.Qdrant.Ping})
	return deps, nil
}

// ensureStorage initializes owned tables, containers and collections. The
// Resources and Jobs listeners require their schemas before accepting writes.
func ensureStorage(ctx context.Context, cfg config.Config, role string, deps *dependencies, logger *slog.Logger) error {
	switch role {
	case "jobs":
		return deps.Table.EnsureJobSchema(ctx)
	case "resources":
		if err := deps.Table.EnsureResourceSchema(ctx); err != nil {
			return err
		}
		return deps.Blob.EnsureContainer(ctx, cfg.Blob.ContainerRaw)
	}
	containers := []string{
		cfg.Blob.ContainerDerived,
		cfg.Blob.ContainerFrames,
		cfg.Blob.ContainerTranscripts,
	}
	if cfg.ResourcesURL == "" {
		containers = append(containers, cfg.Blob.ContainerRaw)
	}
	if role == "api" && cfg.ResourcesURL != "" {
		// In the split topology the index service initializes the derived containers.
		containers = nil
	}
	for _, container := range containers {
		if err := deps.Blob.EnsureContainer(ctx, container); err != nil {
			logger.Error("could not prepare the Blob Storage container",
				slog.String("container", container), slog.String("error", err.Error()))
		}
	}

	if deps.Table != nil {
		if err := deps.Table.EnsureSchema(ctx); err != nil {
			logger.Error("could not prepare the Table Storage schema",
				slog.String("error", err.Error()))
		}
	}
	if deps.Qdrant == nil {
		return nil
	}

	// Text collection: BGE-M3, 1024-dimensional dense vector, cosine.
	textSpec := storage.CollectionSpec{
		Name: cfg.Qdrant.TextCollection,
		Vectors: map[string]storage.VectorParams{
			"dense": {
				Size:     uint64(cfg.Qdrant.TextCollectionVectorSize),
				Distance: storage.DistanceCosine,
			},
		},
		Indexes: payloadIndexes(),
	}
	if _, err := deps.Qdrant.EnsureCollection(ctx, textSpec); err != nil {
		reportEnsureCollectionError(logger, cfg.Qdrant.TextCollection, err)
	}

	// Each visual model uses its own collection and dimension.
	if cfg.Qdrant.VisualCollectionVectorSize > 0 {
		visualSpec := storage.CollectionSpec{
			Name: cfg.Qdrant.VisualCollection,
			Vectors: map[string]storage.VectorParams{
				"dense": {
					Size:     uint64(cfg.Qdrant.VisualCollectionVectorSize),
					Distance: storage.DistanceCosine,
				},
			},
			Indexes: payloadIndexes(),
		}
		if _, err := deps.Qdrant.EnsureCollection(ctx, visualSpec); err != nil {
			reportEnsureCollectionError(logger, cfg.Qdrant.VisualCollection, err)
		}
	} else {
		logger.Warn("visual vector collection skipped: MAR_QDRANT_VISUAL_VECTOR_SIZE is not defined",
			slog.String("collection", cfg.Qdrant.VisualCollection))
	}
	return nil
}

// payloadIndexes returns the payload indexes common to the MAR collections:
// tenant isolation, deletion by resource and filtering by type.
func payloadIndexes() []storage.PayloadIndex {
	return []storage.PayloadIndex{
		{Field: storage.FieldTenantID, Type: storage.IndexKeyword},
		{Field: storage.FieldResourceID, Type: storage.IndexKeyword},
		{Field: storage.FieldContentType, Type: storage.IndexKeyword},
		{Field: storage.FieldIndexVersion, Type: storage.IndexKeyword},
	}
}

// reportEnsureCollectionError distinguishes schema incompatibility (which must
// never be resolved by deleting data) from a transient connection failure.
func reportEnsureCollectionError(logger *slog.Logger, collection string, err error) {
	if errors.Is(err, storage.ErrIncompatibleCollection) {
		logger.Error("the existing collection is incompatible with the configuration; it has not been modified or deleted",
			slog.String("collection", collection), slog.String("error", err.Error()))
		return
	}
	logger.Error("could not prepare the vector collection",
		slog.String("collection", collection), slog.String("error", err.Error()))
}
