package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/platform/storefactory"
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
	Qdrant *qdrant.Store
}

// buildDependencies builds the adapters and registers the availability checks.
// An error here only reflects incoherent configuration (for example,
// incomplete credentials already detected in config.Validate): the mere
// unavailability of a remote service does not prevent startup, because the
// clients are lazy and the state is reflected in /health/ready.
func buildDependencies(cfg config.Config, checks *health.Registry) (*dependencies, error) {
	blobStore, tableStore, err := storefactory.New(cfg)
	if err != nil {
		return nil, err
	}

	vectorStore, err := qdrant.New(qdrant.Config{
		URL:            cfg.Qdrant.URL,
		APIKey:         cfg.Qdrant.APIKey,
		UseTLS:         cfg.Qdrant.UseTLS,
		RequestTimeout: cfg.Qdrant.RequestTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("vector storage: %w", err)
	}

	// The three persistence dependencies of Phase 2 are mandatory: if one does
	// not respond, the service is degraded and /health/ready returns 503.
	checks.Register(
		health.Check{Name: "qdrant", Fn: vectorStore.Ping},
		health.Check{Name: "blob", Fn: blobStore.Ping},
		health.Check{Name: "table", Fn: tableStore.Ping},
	)

	return &dependencies{Blob: blobStore, Table: tableStore, Qdrant: vectorStore}, nil
}

// ensureStorage prepares the local persistent resources idempotently: Blob
// containers, Table tables and Qdrant collections. Failures do not abort
// startup (the availability probe will reflect them) and an existing
// incompatible resource is never deleted or modified.
func ensureStorage(ctx context.Context, cfg config.Config, deps *dependencies, logger *slog.Logger) {
	for _, container := range []string{
		cfg.Blob.ContainerRaw,
		cfg.Blob.ContainerDerived,
		cfg.Blob.ContainerFrames,
		cfg.Blob.ContainerTranscripts,
	} {
		if err := deps.Blob.EnsureContainer(ctx, container); err != nil {
			logger.Error("could not prepare the Blob Storage container",
				slog.String("container", container), slog.String("error", err.Error()))
		}
	}

	if err := deps.Table.EnsureSchema(ctx); err != nil {
		logger.Error("could not prepare the Table Storage schema",
			slog.String("error", err.Error()))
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
