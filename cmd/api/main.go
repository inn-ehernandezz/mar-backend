// Command api: MAR HTTP server. It wires up the dependencies of the current
// phase and manages the lifecycle with graceful shutdown.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mar-backend/internal/api"
	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/accelerator"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/platform/logging"
	"mar-backend/internal/platform/servicebus"
	"mar-backend/internal/processing"
	"mar-backend/internal/rag"
	"mar-backend/internal/storage"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "mar-api: "+err.Error())
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	logger := logging.New(logging.Config{
		Level:       cfg.Log.Level,
		Format:      cfg.Log.Format,
		ServiceName: cfg.ServiceName,
		Env:         cfg.Env,
	}, os.Stdout)

	logger.Info("starting service", slog.Any("config", cfg.SafeSummary()))

	// Availability registry with the mandatory dependencies of Phase 2
	// (Qdrant, Blob and Table). If any does not respond, /health/ready returns 503.
	checks := health.NewRegistry(5 * time.Second)

	deps, err := buildDependencies(cfg, checks)
	if err != nil {
		return err
	}
	defer func() {
		if err := deps.Qdrant.Close(); err != nil {
			logger.Error("closing vector client", slog.String("error", err.Error()))
		}
	}()

	// Idempotent initialization of containers, tables and collections. It is not
	// fatal: if a service is unavailable, startup continues and the
	// availability probe reflects it.
	initCtx, cancelInit := context.WithTimeout(context.Background(), 30*time.Second)
	ensureStorage(initCtx, cfg, deps, logger)
	cancelInit()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	service := &ingestion.Service{
		Objects: deps.Blob, Resources: deps.Table.Resources(), Jobs: deps.Table.Jobs(), RawContainer: cfg.Blob.ContainerRaw,
	}
	if cfg.Processing.Enabled {
		service.ProcessingEnabled = true
		// Business code only sees the tenant-isolated port: the mandatory
		// tenant filter is injected by the wrapper, never by the caller.
		vectors := storage.NewTenantStore(deps.Qdrant)
		service.Processing = processing.FromConfig(cfg, deps.Blob, service.Resources, vectors)
	}
	var queries *rag.Service
	if service.Processing != nil && cfg.Inference.Qwen3URL != "" && cfg.Inference.RerankerURL != "" {
		models := cfg.Inference
		client := &http.Client{
			Timeout: models.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		queries = &rag.Service{
			Search: processing.ContextSearch{Pipeline: service.Processing},
			Tables: service.Processing,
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
			queries.Photos = service.Processing
		}
	}
	if cfg.Bus.Enabled {
		if cfg.Bus.WorkerRoute != "" {
			return errors.New("MAR_WORKER_ROUTE is only supported by mar-worker")
		}
		bus, err := servicebus.New(cfg.Bus)
		if err != nil {
			return fmt.Errorf("Azure Service Bus: %w", err)
		}
		wake := make(chan struct{}, 1)
		service.WakeRelay = func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
		relay := ingestion.Relay{Service: service, Publish: bus.Publish, Logger: logger, Wake: wake}
		relayCtx, cancelRelay := context.WithCancel(ctx)
		relayDone := make(chan struct{})
		go func() {
			defer close(relayDone)
			relay.Run(relayCtx)
		}()
		defer func() {
			cancelRelay()
			<-relayDone
			closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = bus.Close(closeCtx)
		}()
	}

	router := api.NewRouter(api.RouterDeps{
		Config:    cfg,
		Logger:    logger,
		Health:    checks,
		Ingestion: service,
		Queries:   queries,
	})
	server := api.NewServer(cfg, router, logger)

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("HTTP server listening", slog.String("addr", server.Addr()))
		serveErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("HTTP server: %w", err)
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutdown signal received; starting graceful shutdown")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	// The result of the already-closed server is collected so as not to leave the
	// goroutine orphaned.
	if err := <-serveErr; err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("HTTP server: %w", err)
	}

	logger.Info("service stopped")
	return nil
}
