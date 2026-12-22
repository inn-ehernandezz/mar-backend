package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"mar-backend/internal/api"
	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/accelerator"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/processing"
	"mar-backend/internal/rag"
)

func runRAG(ctx context.Context, cfg config.Config, logger *slog.Logger, checks *health.Registry) error {
	if cfg.Processing.IndexURL == "" || cfg.ResourcesURL == "" || cfg.RAGURL != "" {
		return errors.New("the private RAG listener requires remote Index and Resources services and an empty MAR_RAG_URL")
	}
	catalog := ingestion.ResourceClient{OwnerClient: ingestion.NewOwnerClient(cfg.ResourcesURL)}
	index := processing.NewIndexClient(cfg.Processing.IndexURL)
	pipeline := &processing.Pipeline{
		Resources: catalog,
		Originals: catalog,
		Index:     index,
		Extract: processing.HTTPExtractor{
			URL:      cfg.Processing.ExtractorURL,
			ImageURL: cfg.Processing.ImageExtractorURL,
			VideoURL: cfg.Processing.VideoExtractorURL,
			Client:   &http.Client{},
		},
	}
	queries := configureQueries(cfg, pipeline)
	if queries == nil {
		return errors.New("the private RAG listener requires Qwen3 and reranker endpoints")
	}
	checks.Register(
		health.Check{Name: "resources", Fn: catalog.Ping},
		health.Check{Name: "index", Fn: index.Ping},
	)
	router := api.NewRAGRouter(api.RouterDeps{Config: cfg, Logger: logger, Health: checks, Queries: queries})
	return serve(ctx, cfg, router, logger)
}

func configureQueries(cfg config.Config, pipeline *processing.Pipeline) *rag.Service {
	models := cfg.Inference
	if pipeline == nil || models.Qwen3URL == "" || models.RerankerURL == "" {
		return nil
	}
	client := &http.Client{
		Timeout: models.RequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	queries := &rag.Service{
		Search: processing.ContextSearch{Pipeline: pipeline},
		Tables: pipeline,
		Chat: rag.HTTPChat{ModelEndpoint: rag.ModelEndpoint{
			URL: models.Qwen3URL, Model: models.Qwen3Model, APIKey: models.Qwen3APIKey,
			Client: client, GPU: accelerator.NewGPU(models.Qwen3GPUURL, 2), MaxResponseBytes: models.MaxResponseBytes,
		}},
		Ranker: rag.HTTPReranker{ModelEndpoint: rag.ModelEndpoint{
			URL: models.RerankerURL, Model: models.RerankerModel, APIKey: models.RerankerAPIKey,
			Client: client, GPU: accelerator.NewGPU(models.RerankerGPUURL, 1), MaxResponseBytes: models.MaxResponseBytes,
		}},
	}
	if models.Qwen3VisionURL != "" {
		queries.Photos = pipeline
	}
	return queries
}
