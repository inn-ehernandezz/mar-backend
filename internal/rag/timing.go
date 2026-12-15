package rag

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"time"

	"mar-backend/internal/platform/logging"
)

type queryTimingKey struct{}

func startQueryStage(ctx context.Context, stage string) func() {
	timings, ok := ctx.Value(queryTimingKey{}).(map[string]time.Duration)
	if !ok {
		return func() {}
	}
	started := time.Now()
	return func() { timings[stage] += time.Since(started) }
}

func logQueryTiming(ctx context.Context, started time.Time, timings map[string]time.Duration, status string) {
	keys := make([]string, 0, len(timings))
	for stage := range timings {
		keys = append(keys, stage)
	}
	sort.Strings(keys)
	stages := make([]slog.Attr, 0, len(keys))
	for _, stage := range keys {
		stages = append(stages, slog.Int64(stage, timings[stage].Milliseconds()))
	}
	logging.Enrich(ctx, logging.From(ctx)).LogAttrs(ctx, slog.LevelInfo, "query completed",
		slog.String("status", status), slog.Int64("duration_ms", time.Since(started).Milliseconds()),
		slog.GroupAttrs("stages_ms", stages...))
}

func (s *Service) completeStage(ctx context.Context, stage string, messages []Message, tools []Tool, schema json.RawMessage) (Message, error) {
	defer startQueryStage(ctx, stage)()
	return s.Chat.Complete(ctx, messages, tools, schema)
}
