package rag

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"mar-backend/internal/processing"
)

func TestAnswerRequiresSourcesWithVerifiedQuotes(t *testing.T) {
	allowed := map[int]Source{1: {FragmentID: "existente", Page: 6}}
	for _, tc := range []struct {
		name, content, status string
	}{
		{"no evidence", `{"answer":"","source_ids":[]}`, "insufficient_evidence"},
		{"invented source", `{"answer":"Dato inventado","source_ids":[1,9]}`, "insufficient_evidence"},
		{"no references", `{"answer":"Dato sin fuente","source_ids":[]}`, "insufficient_evidence"},
		{"recovered source", `{"answer":"Respuesta","source_ids":[1]}`, "answered"},
		{"JSON object in a code block", "```json\n{\"answer\":\"Respuesta\",\"source_ids\":[1]}\n```", "answered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := answerFromEvidence(tc.content, allowed)
			if err != nil || got.Status != tc.status {
				t.Fatalf("response %+v, error %v", got, err)
			}
			if tc.status == "insufficient_evidence" && (len(got.Sources) != 0 || got.Answer != insufficient().Answer) {
				t.Fatalf("information was returned without a source: %+v", got)
			}
		})
	}
}

func TestSelectQuotesRequiresExactTextFromTheNamedSource(t *testing.T) {
	session := querySession{sources: []Source{
		{Text: "El sábado abre a las 10:00. El domingo permanece cerrado."},
		{Text: "El plazo de devolución es de diez días."},
	}}
	for _, tc := range []struct {
		name, content string
		count         int
	}{
		{"literal quote", `{"quotes":[{"source_id":1,"quote":"El sábado abre a las 10:00."}]}`, 1},
		{"changed action", `{"quotes":[{"source_id":1,"quote":"El sábado cierra a las 10:00."}]}`, 0},
		{"wrong source", `{"quotes":[{"source_id":2,"quote":"El sábado abre a las 10:00."}]}`, 0},
		{"unknown source", `{"quotes":[{"source_id":3,"quote":"El sábado abre a las 10:00."}]}`, 0},
		{"empty quote", `{"quotes":[{"source_id":1,"quote":" "}]}`, 0},
		{"no evidence", `{"quotes":[]}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := session.selectQuotes(tc.content)
			if err != nil || len(got) != tc.count {
				t.Fatalf("received %d quotes, error %v", len(got), err)
			}
			if tc.count > 0 && got[0].Text != session.sources[0].Text {
				t.Fatalf("quote context was lost: %q", got[0].Text)
			}
		})
	}
}

type testRanker func(string, []string) ([]int, error)

func (r testRanker) Rank(_ context.Context, question string, texts []string) ([]int, error) {
	return r(question, texts)
}

func TestRankQuotedSentencesUsesTheOriginalQuestionAndKeepsProvenance(t *testing.T) {
	const question = "¿Qué hay que volver a pedir?"
	const opening = "Se conservan los vectores."
	const answer = "Habría que volver a pedir los archivos originales."
	service := Service{Ranker: testRanker(func(query string, texts []string) ([]int, error) {
		if query != question || !slices.Equal(texts, []string{opening, answer}) {
			t.Fatalf("reranker input %q, %q", query, texts)
		}
		return []int{1}, nil
	})}

	got, err := service.rankQuotedSentences(t.Context(), question, []passageQuote{{ID: 6, Text: opening + " " + answer}})
	if err != nil || !slices.Equal(got, []passageQuote{{ID: 6, Text: answer}}) {
		t.Fatalf("quotes %v, error %v", got, err)
	}
}

type testChat func([]Message, json.RawMessage) Message

func (c testChat) Complete(_ context.Context, messages []Message, _ []Tool, schema json.RawMessage) (Message, error) {
	return c(messages, schema), nil
}

func TestRejectsIncompleteAnswerWithAValidCitation(t *testing.T) {
	const question = "¿Qué tres ideas se defienden cada día?"
	const passage = "Las ideas de justicia, libertad e igualdad se defienden cada día."
	calls := 0
	session := querySession{
		sources: []Source{{FragmentID: "speech", Text: passage}},
		service: &Service{Chat: testChat(func(messages []Message, schema json.RawMessage) Message {
			calls++
			switch string(schema) {
			case answerSchema:
				return Message{Content: `{"answer":"Se defienden cada día.","source_ids":[1]}`}
			case verificationSchema:
				input := messages[1].Content
				if !strings.Contains(input, question) || !strings.Contains(input, passage) ||
					!strings.Contains(input, `"answer":"Se defienden cada día."`) {
					t.Fatalf("missing question, answer or cited text: %s", input)
				}
				return Message{Content: `{"supported":false,"reason":"La respuesta no enumera las ideas."}`}
			default:
				t.Fatalf("unexpected schema: %s", schema)
				return Message{}
			}
		})},
	}
	got, err := session.generate(t.Context(), question, []passageQuote{{ID: 1, Text: passage}})
	if err != nil || got.Status != "insufficient_evidence" || len(got.Sources) != 0 || calls != 2 {
		t.Fatalf("incomplete answer accepted: %+v, calls=%d, err=%v", got, calls, err)
	}
}

type testSearcher []processing.Result

func (s testSearcher) Search(context.Context, string, string, string, int) ([]processing.Result, error) {
	return s, nil
}

func TestScopedPhotoKeepsOCRAndDescriptionWhenRerankerDropsThem(t *testing.T) {
	session := querySession{
		resourceID: "image",
		service: &Service{
			Search: testSearcher{
				{ResourceID: "image", ContentType: "image/png", FragmentID: "ocr", Text: "MARINA NORTE"},
				{ResourceID: "image", ContentType: "image/png", FragmentID: "caption", Text: "A red circle next to a sign."},
			},
			Ranker: testRanker(func(string, []string) ([]int, error) { return nil, nil }),
		},
	}
	found, err := session.retrieve(t.Context(), "¿Qué dice el cartel?")
	if err != nil || len(found) != 2 || found[0].FragmentID != "ocr" || found[1].FragmentID != "caption" {
		t.Fatalf("missing complementary image evidence: %+v, %v", found, err)
	}
}

func TestImageLocationKeepsTheCitedSpatialRelation(t *testing.T) {
	const question = "¿Dónde está el gato?"
	const passage = "A cat is on top of an awning."
	source := Source{FragmentID: "description", ContentType: "image/jpeg", Text: passage}
	session := querySession{
		sources: []Source{source},
		service: &Service{Chat: testChat(func(messages []Message, schema json.RawMessage) Message {
			switch string(schema) {
			case quotesSchema:
				return Message{Content: `{"quotes":[{"source_id":1,"quote":"` + passage + `"}]}`}
			case answerSchema:
				return Message{Content: `{"answer":"El gato está encima de un toldo.","source_ids":[1]}`}
			case verificationSchema:
				if !strings.Contains(messages[1].Content, passage) {
					t.Fatalf("missing original spatial evidence: %s", messages[1].Content)
				}
				return Message{Content: `{"reason":"La cita localiza al gato.","supported":true}`}
			default:
				t.Fatalf("unexpected schema: %s", schema)
				return Message{}
			}
		})},
	}
	got, err := session.answerImage(t.Context(), question, []evidence{{ID: 1, Source: source}})
	if err != nil || got.Status != "answered" || got.Answer != "El gato está encima de un toldo." || len(got.Sources) != 1 {
		t.Fatalf("wrong photo location: %+v, %v", got, err)
	}
}

func TestScopedPhotoRequiresEvidenceForTheRequestedCorner(t *testing.T) {
	session := querySession{
		resourceID: "image",
		service: &Service{
			Search: testSearcher{
				{ResourceID: "image", ContentType: "image/jpeg", FragmentID: "ocr", Text: "A A"},
				{ResourceID: "image", ContentType: "image/jpeg", FragmentID: "scene", Text: "A market with shops and awnings."},
			},
		},
	}
	found, err := session.retrieve(t.Context(), "¿Qué se ve en la ventana de arriba a la derecha?")
	if err != nil || len(found) != 0 {
		t.Fatalf("accepted unlocated observations: %+v, %v", found, err)
	}
}

func TestCSVRowIDSurvivesRerankerFiltering(t *testing.T) {
	const question = "¿Qué descuento se aplicó en la venta V0004?"
	session := querySession{service: &Service{
		Search: testSearcher{
			{FileName: "ventas.csv", FragmentID: "other", Text: "id_venta: V0002 | descuento_pct: 0"},
			{FileName: "ventas.csv", FragmentID: "target", Text: "id_venta: V0004 | descuento_pct: 20", Cells: "row 5"},
		},
		Ranker: testRanker(func(string, []string) ([]int, error) { return []int{0}, nil }),
	}}
	got, err := session.retrieve(t.Context(), question)
	if err != nil || len(got) == 0 || got[0].FragmentID != "target" || got[0].Cells != "row 5" {
		t.Fatalf("exact CSV row was lost: %+v, %v", got, err)
	}
	if csvRowIDInQuestion("¿Qué descuento tiene V00040?", "id_venta: V0004 | descuento_pct: 20") {
		t.Fatal("accepted a partial row ID")
	}
}
