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
	role := "api"
	if len(os.Args) > 1 {
		role = os.Args[1]
	}
	if err := run(role); err != nil {
		fmt.Fprintln(os.Stderr, "mar-api: "+err.Error())
		os.Exit(1)
	}
}

func run(role string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	switch role {
	case "api", "index", "resources", "jobs":
	default:
		return errors.New("unknown service role")
	}
	if role != "api" && cfg.IsProduction() {
		return errors.New("private listeners require service authentication before production use")
	}
	if role == "index" {
		if !cfg.Processing.Enabled || cfg.Processing.IndexURL != "" {
			return errors.New("the index listener requires processing and local vector storage")
		}
		cfg.Server.RequestTimeout = max(cfg.Server.RequestTimeout, 20*time.Minute)
		cfg.Server.WriteTimeout = max(cfg.Server.WriteTimeout, cfg.Server.RequestTimeout+time.Minute)
	}
	if cfg.Bus.WorkerRoute != "" {
		return errors.New("MAR_WORKER_ROUTE is only supported by mar-worker")
	}
	switch role {
	case "api", "index":
		if (cfg.ResourcesURL == "") != (cfg.JobsURL == "") {
			return errors.New("MAR_RESOURCES_URL and MAR_JOBS_URL must be configured together")
		}
	case "resources":
		if cfg.ResourcesURL != "" || cfg.JobsURL == "" {
			return errors.New("the resources listener requires MAR_JOBS_URL and local catalog storage")
		}
	case "jobs":
		if cfg.ResourcesURL != "" || cfg.JobsURL != "" {
			return errors.New("the jobs listener requires local job storage")
		}
	}

	logger := logging.New(logging.Config{
		Level:       cfg.Log.Level,
		Format:      cfg.Log.Format,
		ServiceName: cfg.ServiceName,
		Env:         cfg.Env,
	}, os.Stdout)

	logger.Info("starting service", slog.Any("config", cfg.SafeSummary()))

	// Readiness reflects the dependencies required by this service role.
	checks := health.NewRegistry(5 * time.Second)

	deps, err := buildDependencies(cfg, role, checks)
	if err != nil {
		return err
	}
	if deps.Qdrant != nil {
		defer func() {
			if err := deps.Qdrant.Close(); err != nil {
				logger.Error("closing vector client", slog.String("error", err.Error()))
			}
		}()
	}

	initCtx, cancelInit := context.WithTimeout(context.Background(), 30*time.Second)
	err = ensureStorage(initCtx, cfg, role, deps, logger)
	cancelInit()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	routerDeps := api.RouterDeps{Config: cfg, Logger: logger, Health: checks}

	var jobs interface {
		ingestion.JobReader
		ingestion.JobSubmitter
	}
	if cfg.JobsURL != "" {
		client := ingestion.NewOwnerClient(cfg.JobsURL)
		checks.Register(health.Check{Name: "jobs", Fn: client.Ping})
		jobs = ingestion.JobClient{OwnerClient: client}
	} else {
		owner := &ingestion.JobService{Store: deps.Table.Jobs()}
		routerDeps.JobService = owner
		jobs = owner
		if cfg.Bus.Enabled && (role == "api" || role == "jobs") {
			cleanup, err := startJobRelay(ctx, cfg, logger, owner)
			if err != nil {
				return err
			}
			defer cleanup()
		}
	}

	if role == "jobs" {
		return serve(ctx, cfg, api.NewJobsRouter(routerDeps), logger)
	}

	var catalog storage.ResourceIndexAccess
	var originals storage.OriginalReader
	if cfg.ResourcesURL != "" {
		client := ingestion.NewOwnerClient(cfg.ResourcesURL)
		checks.Register(health.Check{Name: "resources", Fn: client.Ping})
		owner := ingestion.ResourceClient{OwnerClient: client}
		catalog, originals = owner, owner
	} else {
		local := deps.Table.Resources()
		catalog = local
		routerDeps.Ingestion = &ingestion.Service{
			Objects: deps.Blob, Resources: local, Jobs: jobs,
			RawContainer: cfg.Blob.ContainerRaw, ProcessingEnabled: cfg.Processing.Enabled,
		}
	}

	if role == "resources" {
		service := routerDeps.Ingestion
		service.Submissions = deps.Table.Submissions()
		reconcileCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			service.ReconcileSubmissions(reconcileCtx, logger)
		}()
		defer func() {
			cancel()
			<-done
		}()
		return serve(ctx, cfg, api.NewResourceRouter(routerDeps), logger)
	}

	if cfg.Processing.Enabled {
		routerDeps.Processing = processing.FromConfig(cfg, deps.Blob, catalog, deps.Qdrant)
		routerDeps.Processing.Originals = originals
	}
	if role == "index" {
		return serve(ctx, cfg, api.NewIndexRouter(cfg, logger, checks, routerDeps.Processing, jobs), logger)
	}

	var queries *rag.Service
	if routerDeps.Processing != nil && cfg.Inference.Qwen3URL != "" && cfg.Inference.RerankerURL != "" {
		models := cfg.Inference
		client := &http.Client{
			Timeout: models.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		queries = &rag.Service{
			Search: processing.ContextSearch{Pipeline: routerDeps.Processing},
			Tables: routerDeps.Processing,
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
			queries.Photos = routerDeps.Processing
		}
	}
	routerDeps.Queries = queries
	routerDeps.ResourcesURL, routerDeps.JobsURL = cfg.ResourcesURL, cfg.JobsURL
	return serve(ctx, cfg, api.NewRouter(routerDeps), logger)
}

func startJobRelay(ctx context.Context, cfg config.Config, logger *slog.Logger, owner *ingestion.JobService) (func(), error) {
	bus, err := servicebus.New(cfg.Bus)
	if err != nil {
		return nil, fmt.Errorf("Azure Service Bus: %w", err)
	}
	wake := make(chan struct{}, 1)
	owner.WakeRelay = func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	relay := ingestion.Relay{Service: owner, Publish: bus.Publish, Logger: logger, Wake: wake}
	relayCtx, cancelRelay := context.WithCancel(ctx)
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		relay.Run(relayCtx)
	}()
	return func() {
		cancelRelay()
		<-relayDone
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := bus.Close(closeCtx); err != nil {
			logger.Warn("could not close the Service Bus client")
		}
	}, nil
}

func serve(ctx context.Context, cfg config.Config, router http.Handler, logger *slog.Logger) error {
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
