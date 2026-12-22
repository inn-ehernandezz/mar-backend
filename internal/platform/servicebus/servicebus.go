package servicebus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus"

	"mar-backend/internal/ingestion"
	"mar-backend/internal/platform/config"
	"mar-backend/internal/storage"
)

type Bus struct {
	client       *azservicebus.Client
	senders      map[storage.OutboxRoute]*azservicebus.Sender
	receiveQueue string
	workerRoute  storage.OutboxRoute
}

func New(cfg config.BusConfig) (*Bus, error) {
	client, err := azservicebus.NewClientFromConnectionString(cfg.ConnectionString, nil)
	if err != nil {
		return nil, err
	}
	queues := map[storage.OutboxRoute]string{
		"":                      cfg.QueueIngestion,
		storage.OutboxDocuments: cfg.QueueDocuments,
		storage.OutboxImages:    cfg.QueueImages,
		storage.OutboxAudio:     cfg.QueueAudio,
		storage.OutboxVideo:     cfg.QueueVideo,
	}
	route := storage.OutboxRoute(cfg.WorkerRoute)
	bus := &Bus{client: client, receiveQueue: queues[route], workerRoute: route}
	if route != "" {
		return bus, nil
	}
	bus.senders = make(map[storage.OutboxRoute]*azservicebus.Sender, len(queues))
	for destination, queue := range queues {
		if queue == "" {
			continue
		}
		sender, err := client.NewSender(queue, nil)
		if err != nil {
			_ = client.Close(context.Background())
			return nil, fmt.Errorf("create sender for queue %s: %w", queue, err)
		}
		bus.senders[destination] = sender
	}
	return bus, nil
}

func (b *Bus) Close(ctx context.Context) error {
	return b.client.Close(ctx)
}

func (b *Bus) Publish(ctx context.Context, entry storage.OutboxEntry) error {
	sender := b.senders[entry.Route]
	if sender == nil {
		sender = b.senders[""]
	}
	if sender == nil {
		return errors.New("Service Bus publishing is disabled on this worker")
	}
	contentType := "application/json"
	return sender.SendMessage(ctx, &azservicebus.Message{
		MessageID: &entry.ID, ContentType: &contentType, Body: entry.Body,
	}, nil)
}

func (b *Bus) Consume(ctx context.Context, service *ingestion.Service, logger *slog.Logger) error {
	receiver, err := b.client.NewReceiverForQueue(b.receiveQueue, nil)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = receiver.Close(closeCtx)
	}()

	for ctx.Err() == nil {
		messages, err := receiver.ReceiveMessages(ctx, 1, nil)
		if err != nil {
			if ctx.Err() == nil {
				logger.Error("error receiving from Service Bus", "error", err)
				wait(ctx)
			}
			continue
		}
		for _, message := range messages {
			handle(ctx, receiver, message, service, b.workerRoute, logger)
		}
	}
	return nil
}

func handle(ctx context.Context, receiver *azservicebus.Receiver, message *azservicebus.ReceivedMessage, service *ingestion.Service, route storage.OutboxRoute, logger *slog.Logger) {
	var event ingestion.Event
	reason := "invalid_ingestion_event"
	var processErr error
	if json.Unmarshal(message.Body, &event) == nil {
		logger = logger.With("job_id", event.JobID, "tenant_id", event.TenantID, "request_id", event.RequestID)
		processCtx, cancel := context.WithCancel(ctx)
		renewed := make(chan struct{})
		go func() {
			defer close(renewed)
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-processCtx.Done():
					return
				case <-ticker.C:
					lockCtx, stop := context.WithTimeout(processCtx, 5*time.Second)
					err := receiver.RenewMessageLock(lockCtx, message, nil)
					stop()
					if err != nil && processCtx.Err() == nil {
						logger.Warn("the Service Bus lock was lost", "error", err)
						cancel()
						return
					}
				}
			}
		}()
		reason, processErr = service.ProcessOnRoute(processCtx, event, route)
		cancel()
		<-renewed
	}

	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var err error
	switch {
	case processErr != nil:
		logger.Info("ingestion delivery pending retry", "error", processErr)
		wait(ctx)
		err = receiver.AbandonMessage(settleCtx, message, nil)
	case reason != "":
		logger.Warn("ingestion message sent to DLQ", "reason", reason)
		err = receiver.DeadLetterMessage(settleCtx, message, &azservicebus.DeadLetterOptions{Reason: &reason})
	default:
		err = receiver.CompleteMessage(settleCtx, message, nil)
	}
	if err != nil {
		logger.Warn("could not settle the ingestion message", "error", err)
	}
}

func wait(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}
