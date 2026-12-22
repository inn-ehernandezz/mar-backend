package rag

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

func TestVideoEvidenceKeepsBothFramesAndSpeech(t *testing.T) {
	start, later := int64(0), int64(1500)
	hits := []processing.Result{
		{Section: processing.VideoSpeechSection, ContentType: "video/mp4", StartMS: &start},
		{Section: processing.VideoSpeechSection, ContentType: "video/mp4", StartMS: &later},
		{Section: processing.VideoFrameSection, ContentType: "video/mp4", StartMS: &start},
		{Section: processing.VideoFrameSection, ContentType: "video/mp4", StartMS: &later},
	}
	order := videoEvidenceOrder(hits, []int{0, 1, 3, 2})
	if !slices.Equal(order[:3], []int{2, 3, 0}) && !slices.Equal(order[:3], []int{3, 2, 0}) {
		t.Fatalf("expected both frames and speech in the first three results, got %v", order)
	}
}

func TestVideoSpeechQuestionDistinguishesSigns(t *testing.T) {
	for _, question := range []string{"¿Qué dice el narrador?", "What does the speaker say?", "¿Qué código se indica en la locución?"} {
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

func TestVideoInspectionTarget(t *testing.T) {
	for question, want := range map[string]string{
		"What happens at 00:01.800?":                       "1.8",
		"¿Qué se ve en 01:02:03,250?":                      "3723.25",
		"¿Qué aparece al principio?":                       "first",
		"¿De qué color es la figura en la segunda escena?": "second",
		"¿Cómo cambia la figura entre las dos escenas?":    "first,second",
		"Compare 00:01, 00:05.200 and 00:01.0":             "1,5.2",
		"¿Qué ocurre en 00:65?":                            "",
	} {
		if got := videoInspectionTarget(question); got != want {
			t.Errorf("videoInspectionTarget(%q) = %q, want %q", question, got, want)
		}
	}
}

func TestVideoTrackRemainsScopedDuringFollowUpSearch(t *testing.T) {
	start, end := int64(1000), int64(2000)
	for question, want := range map[string]string{
		"¿Qué código se indica en la locución?": "speech",
		"¿De qué color es la figura?":           "frame",
	} {
		session := querySession{resourceID: "video", question: question, service: &Service{
			Search: testSearcher{
				{ResourceID: "video", FragmentID: "frame", ContentType: "video/mp4", Section: processing.VideoFrameSection, Text: "Red square with ABC.", StartMS: &start, EndMS: &end},
				{ResourceID: "video", FragmentID: "speech", ContentType: "video/mp4", Section: processing.VideoSpeechSection, Text: "Code XYZ.", StartMS: &start, EndMS: &end},
				{ResourceID: "other", FragmentID: "other", ContentType: "video/mp4", Section: processing.VideoSpeechSection, Text: "Code LMN.", StartMS: &start, EndMS: &end},
			},
			Ranker: testRanker(func(string, []string) ([]int, error) { return []int{0}, nil }),
		}}
		got, err := session.retrieve(t.Context(), "Read the sign on screen")
		if err != nil || len(got) != 1 || got[0].FragmentID != want {
			t.Fatalf("%q: wanted %s, got %+v, error %v", question, want, got, err)
		}
	}
}

type videoTestTransport func(*http.Request) (*http.Response, error)

func (f videoTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type videoTestResources struct {
	storage.ResourceRepository
	get func(tenant, resourceID string) storage.Resource
}

func (r videoTestResources) Get(_ context.Context, tenant, resourceID string) (storage.Resource, error) {
	return r.get(tenant, resourceID), nil
}

type videoTestObjects struct {
	storage.ObjectStore
}

func (videoTestObjects) Get(context.Context, string, string) (storage.ObjectReader, error) {
	return storage.ObjectReader{Body: io.NopCloser(strings.NewReader("clip"))}, nil
}

func TestVideoComparisonRequiresBothFrameCitations(t *testing.T) {
	for _, tc := range []struct {
		name, ids, status string
		structured        bool
	}{
		{"both frames", "[1,2]", "answered", false},
		{"one of two frames", "[1]", "insufficient_evidence", false},
		{"structured observations skip text inference", "", "answered", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := Service{
				Photos: &processing.Pipeline{
					Resources: videoTestResources{get: func(tenant, resourceID string) storage.Resource {
						if tenant != "tenant" || resourceID != "video" {
							t.Fatalf("unexpected resource scope %q / %q", tenant, resourceID)
						}
						return storage.Resource{TenantID: tenant, ResourceID: resourceID, ContentType: "video/webm", Status: storage.ResourceProcessed, FileSize: 4}
					}},
					Objects: videoTestObjects{},
					Extract: processing.HTTPExtractor{
						URL: "http://extractor",
						Client: &http.Client{Transport: videoTestTransport(func(req *http.Request) (*http.Response, error) {
							if req.URL.Path != "/inspect-video" || req.Header.Get("X-Video-Time") != "1,5" {
								t.Fatalf("unexpected video inspection request %s / %q", req.URL.Path, req.Header.Get("X-Video-Time"))
							}
							body := `{"fragments":[{"text":"Red figure on the left","section":"Video frame","start_ms":1010,"end_ms":1011},{"text":"Blue figure on the right","section":"Video frame","start_ms":5030,"end_ms":5031}]}`
							if tc.structured {
								body = strings.ReplaceAll(body, `"section":"Video frame"`, `"section":"Video frame","figure_observation":true`)
							}
							return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
						})},
					},
				},
				Chat: testChat(func(messages []Message, schema json.RawMessage) Message {
					if tc.structured {
						t.Fatal("structured comparison called the text model")
					}
					if string(schema) == answerSchema {
						return Message{Content: `{"answer":"The figure is red on the left and then blue on the right.","source_ids":` + tc.ids + `}`}
					}
					if tc.status == "answered" && (!strings.Contains(messages[1].Content, "1010") || !strings.Contains(messages[1].Content, "5030")) {
						t.Fatalf("verification did not receive both timestamps: %s", messages[1].Content)
					}
					return Message{Content: `{"reason":"Observed positions and colors.","supported":true}`}
				}),
			}
			result, err := service.Query(t.Context(), "tenant", "How does the figure change between 00:01 and 00:05?", "video")
			if err != nil || result.Status != tc.status {
				t.Fatalf("expected %s, got %+v, error %v", tc.status, result, err)
			}
			if tc.status == "answered" && (len(result.Sources) != 2 || *result.Sources[0].StartMS != 1010 || *result.Sources[1].StartMS != 5030) {
				t.Fatalf("wrong cited frames: %+v", result.Sources)
			}
		})
	}
}

func TestDescribeFigureChangeUsesObservedValuesInTimeOrder(t *testing.T) {
	earlier, later := int64(0), int64(4000)
	sources := []Source{
		{StartMS: &later, Text: "Cuadrado naranja, a la derecha."},
		{StartMS: &earlier, Text: "Cuadrado azul, a la izquierda."},
	}
	result := describeFigureChange("¿Cómo cambia la figura entre las dos escenas?", sources)
	want := "Primer instante: Cuadrado azul, a la izquierda. Segundo instante: Cuadrado naranja, a la derecha."
	if result.Answer != want || len(result.Sources) != 2 || *result.Sources[0].StartMS != earlier {
		t.Fatalf("comparison lost the observed state or order: %+v", result)
	}
}
