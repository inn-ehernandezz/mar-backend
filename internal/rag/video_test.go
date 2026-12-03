package rag

import (
	"slices"
	"testing"

	"mar-backend/internal/processing"
)

func TestVideoEvidenceKeepsBothFramesAndSpeech(t *testing.T) {
	start, later := int64(0), int64(1500)
	hits := []processing.Result{
		{Section: "Lo que se oye", ContentType: "video/mp4", StartMS: &start},
		{Section: "Lo que se oye", ContentType: "video/mp4", StartMS: &later},
		{Section: "Lo que se ve", ContentType: "video/mp4", StartMS: &start},
		{Section: "Lo que se ve", ContentType: "video/mp4", StartMS: &later},
	}
	order := videoEvidenceOrder(hits, []int{0, 1, 3, 2})
	if !slices.Equal(order[:3], []int{2, 3, 0}) && !slices.Equal(order[:3], []int{3, 2, 0}) {
		t.Fatalf("expected both frames and speech in the first three results, got %v", order)
	}
}

func TestVideoSpeechQuestionDistinguishesSigns(t *testing.T) {
	for _, question := range []string{"¿Qué dice el narrador?", "What does the speaker say?"} {
		if !asksForVideoSpeech(question) {
			t.Errorf("expected a speech question for %q", question)
		}
	}
	for _, question := range []string{"¿Qué dice el cartel?", "What day does the sign say it is closed?"} {
		if asksForVideoSpeech(question) {
			t.Errorf("expected a visual question for %q", question)
		}
	}
}

func TestRequestedVideoTime(t *testing.T) {
	for question, want := range map[string]string{
		"What happens at 00:01.800?":  "1.800",
		"¿Qué se ve en 01:02:03,250?": "3723.250",
		"¿Qué aparece al principio?":  "",
		"¿Qué ocurre en 00:65?":       "",
	} {
		if got := requestedVideoTime(question); got != want {
			t.Errorf("requestedVideoTime(%q) = %q, want %q", question, got, want)
		}
	}
}
