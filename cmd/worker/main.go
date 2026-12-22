// Command worker processes ingestion jobs from Azure Service Bus.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/logging"
	"mar-backend/internal/platform/servicebus"
	"mar-backend/internal/platform/storefactory"
	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
	"mar-backend/internal/storage/qdrant"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "mar-worker:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if !cfg.Bus.Enabled {
		return fmt.Errorf("MAR_SERVICEBUS_ENABLED=true is required")
	}
	logger := logging.New(logging.Config{
		Level: cfg.Log.Level, Format: cfg.Log.Format, ServiceName: cfg.ServiceName + "-worker", Env: cfg.Env,
	}, os.Stdout)
	if (cfg.ResourcesURL == "") != (cfg.JobsURL == "") {
		return fmt.Errorf("MAR_RESOURCES_URL and MAR_JOBS_URL must be configured together")
	}
	if cfg.ResourcesURL != "" && cfg.Processing.Enabled && cfg.Processing.IndexURL == "" {
		return fmt.Errorf("the split processing worker requires MAR_INDEX_URL")
	}
	objects, err := storefactory.NewBlob(cfg)
	if err != nil {
		return err
	}
	bus, err := servicebus.New(cfg.Bus)
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = bus.Close(ctx)
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	service := &ingestion.Worker{Objects: objects, RawContainer: cfg.Blob.ContainerRaw}
	var catalog storage.ResourceIndexAccess
	var owner *ingestion.JobService
	if cfg.JobsURL != "" {
		service.Jobs = ingestion.JobClient{OwnerClient: ingestion.NewOwnerClient(cfg.JobsURL)}
		resources := ingestion.ResourceClient{OwnerClient: ingestion.NewOwnerClient(cfg.ResourcesURL)}
		catalog, service.Originals = resources, resources
	} else {
		tables, err := storefactory.NewTable(cfg)
		if err != nil {
			return err
		}
		owner = &ingestion.JobService{Store: tables.Jobs()}
		service.Jobs = owner
		catalog = tables.Resources()
	}
	service.Resources = catalog

	if cfg.Processing.Enabled {
		var vectors storage.TenantVectorStore
		if cfg.Processing.IndexURL == "" {
			index, err := qdrant.New(qdrant.Config{
				URL: cfg.Qdrant.URL, APIKey: cfg.Qdrant.APIKey, UseTLS: cfg.Qdrant.UseTLS,
				RequestTimeout: cfg.Qdrant.RequestTimeout,
			})
			if err != nil {
				return err
			}
			defer index.Close()
			vectors = storage.NewTenantStore(index)
		}
		service.Processing = processing.FromConfig(cfg, objects, catalog, vectors)
		service.Processing.Originals = service.Originals
	}
	var workers sync.WaitGroup
	if owner != nil && cfg.Bus.WorkerRoute == "" {
		relay := ingestion.Relay{Service: owner, Publish: bus.Publish, Logger: logger}
		workers.Go(func() { relay.Run(ctx) })
	}

	consumerErrors := make(chan error, cfg.Bus.MaxConcurrent)
	for range cfg.Bus.MaxConcurrent {
		workers.Go(func() {
			if err := bus.Consume(ctx, service, logger); err != nil {
				consumerErrors <- err
			}
		})
	}
	logger.Info("ingestion worker started", "route", cfg.Bus.WorkerRoute, "concurrency", cfg.Bus.MaxConcurrent)
	select {
	case <-ctx.Done():
	case err = <-consumerErrors:
	}
	stop()
	workers.Wait()
	return err
}
