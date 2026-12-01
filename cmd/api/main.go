// Comando api: servidor HTTP de MAR. Compone las dependencias de la fase
// actual y gestiona el ciclo de vida con cierre ordenado.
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

	"mar-backend/internal/documents"
	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/platform/health"
	"mar-backend/internal/platform/httpapi"
	"mar-backend/internal/platform/inference"
	"mar-backend/internal/platform/logging"
	"mar-backend/internal/platform/servicebus"
	"mar-backend/internal/rag"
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
		return fmt.Errorf("configuración inválida: %w", err)
	}

	logger := logging.New(logging.Config{
		Level:       cfg.Log.Level,
		Format:      cfg.Log.Format,
		ServiceName: cfg.ServiceName,
		Env:         cfg.Env,
	}, os.Stdout)

	logger.Info("iniciando servicio", slog.Any("config", cfg.SafeSummary()))

	// Registro de disponibilidad con las dependencias obligatorias de la Fase 2
	// (Qdrant, Blob y Table). Si alguna no responde, /health/ready devuelve 503.
	checks := health.NewRegistry(5 * time.Second)

	deps, err := buildDependencies(cfg, checks)
	if err != nil {
		return err
	}
	defer func() {
		if err := deps.Qdrant.Close(); err != nil {
			logger.Error("cierre del cliente vectorial", slog.String("error", err.Error()))
		}
	}()

	// Inicialización idempotente de contenedores, tablas y colecciones. No es
	// fatal: si un servicio no está disponible, el arranque continúa y la sonda
	// de disponibilidad lo refleja.
	initCtx, cancelInit := context.WithTimeout(context.Background(), 30*time.Second)
	ensureStorage(initCtx, cfg, deps, logger)
	cancelInit()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	service := &ingestion.Service{
		Objects: deps.Blob, Resources: deps.Table.Resources(), Jobs: deps.Table.Jobs(), RawContainer: cfg.Blob.ContainerRaw,
	}
	if cfg.Documents.Enabled {
		service.DocumentsEnabled = true
		service.Documents = documents.FromConfig(cfg, deps.Blob, service.Resources, deps.Qdrant)
	}
	var queries *rag.Service
	if service.Documents != nil && cfg.Inference.Qwen3URL != "" && cfg.Inference.RerankerURL != "" {
		models := cfg.Inference
		client := &http.Client{
			Timeout: models.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		queries = &rag.Service{
			Search: documents.ContextSearch{Pipeline: service.Documents},
			Chat: rag.HTTPChat{ModelEndpoint: rag.ModelEndpoint{
				URL: models.Qwen3URL, Model: models.Qwen3Model, APIKey: models.Qwen3APIKey,
				Client: client, GPU: inference.NewGPU(models.Qwen3GPUURL, 2), MaxResponseBytes: models.MaxResponseBytes,
			}},
			Ranker: rag.HTTPReranker{ModelEndpoint: rag.ModelEndpoint{
				URL: models.RerankerURL, Model: models.RerankerModel, APIKey: models.RerankerAPIKey,
				Client: client, GPU: inference.NewGPU(models.RerankerGPUURL, 1), MaxResponseBytes: models.MaxResponseBytes,
			}},
		}
		if models.Qwen3VisionURL != "" {
			queries.Photos = service.Documents
		}
	}
	if cfg.Bus.Enabled {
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

	router := httpapi.NewRouter(httpapi.RouterDeps{
		Config:    cfg,
		Logger:    logger,
		Health:    checks,
		Ingestion: service,
		Queries:   queries,
	})
	server := httpapi.NewServer(cfg, router, logger)

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("servidor HTTP escuchando", slog.String("addr", server.Addr()))
		serveErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("servidor HTTP: %w", err)
		}
		return nil
	case <-ctx.Done():
		logger.Info("señal de parada recibida; iniciando cierre ordenado")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("cierre ordenado: %w", err)
	}
	// Se recoge el resultado del servidor ya cerrado para no dejar la goroutine
	// huérfana.
	if err := <-serveErr; err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("servidor HTTP: %w", err)
	}

	logger.Info("servicio detenido")
	return nil
}
