package rag

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"mar-backend/internal/platform/logging"
)

func TestSpokenFactQueryRecordsStagesWithoutLoggingTheQuestionOrAnswer(t *testing.T) {
	const question = "When does the reading club meet?"
	const quote = "The reading club meets on Friday at five. The organizers thank the volunteers."
	var logs bytes.Buffer
	ctx := logging.With(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
	ctx = logging.WithRequestID(ctx, "timing-test")
	start, end := int64(0), int64(2000)
	service := Service{
		Search: testSearcher{{ResourceID: "audio", FragmentID: "speech", ContentType: "audio/mpeg",
			Text: quote, StartMS: &start, EndMS: &end}},
		Ranker: testRanker(func(string, []string) ([]int, error) { return []int{0}, nil }),
		Chat: testChat(func(messages []Message, schema json.RawMessage) Message {
			if string(schema) == answerSchema {
				if !strings.Contains(messages[0].Content, "one short sentence") {
					t.Fatal("spoken fact prompt did not request a concise answer")
				}
				return Message{Content: `{"answer":"Friday at five.","source_ids":[1]}`}
			}
			return Message{Content: `{"reason":"The cited transcript states the meeting time.","supported":true}`}
		}),
	}
	result, err := service.Query(ctx, "tenant", question, "audio")
	if err != nil || result.Answer != "Friday at five." || len(result.Sources) != 1 {
		t.Fatalf("unexpected answer: %+v, %v", result, err)
	}
	var event struct {
		RequestID string           `json:"request_id"`
		Status    string           `json:"status"`
		Stages    map[string]int64 `json:"stages_ms"`
	}
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.RequestID != "timing-test" || event.Status != "answered" {
		t.Fatalf("unexpected timing event: %q, error %v", logs.String(), err)
	}
	for _, stage := range []string{"retrieval", "reranking", "generation", "verification"} {
		if _, ok := event.Stages[stage]; !ok {
			t.Errorf("missing stage %q", stage)
		}
	}
	for _, content := range []string{question, quote, result.Answer} {
		if strings.Contains(logs.String(), content) {
			t.Errorf("timing contains query content")
		}
	}
}
