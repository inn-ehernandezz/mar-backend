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

func TestGenerateVerifiesAndReturnsOnlySelectedPassage(t *testing.T) {
	const question = "¿Hay aparcamiento gratuito?"
	const denial = "El centro no dispone de aparcamiento gratuito."
	const address = "El centro está en Vigo."
	for _, tc := range []struct {
		name, quote, status string
	}{
		{"missing mention", address, "insufficient_evidence"},
		{"explicit denial", denial, "answered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := querySession{
				sources: []Source{{FragmentID: "fragment", Text: address + " " + denial}},
				service: &Service{Chat: testChat(func(messages []Message, schema json.RawMessage) Message {
					if string(schema) == answerSchema {
						return Message{Content: `{"answer":"No hay aparcamiento gratuito.","source_ids":[1]}`}
					}
					if string(schema) != verificationSchema || !strings.Contains(messages[0].Content, presenceVerification) {
						t.Fatalf("unexpected verification request: %s", schema)
					}
					var input struct{ Sources []string }
					if err := json.Unmarshal([]byte(messages[1].Content), &input); err != nil || !slices.Equal(input.Sources, []string{tc.quote}) {
						t.Fatalf("verification sources = %q, error = %v", input.Sources, err)
					}
					if tc.quote == denial {
						return Message{Content: `{"reason":"The quote explicitly denies free parking.","supported":true}`}
					}
					return Message{Content: `{"reason":"The quote only states the city.","supported":false}`}
				})},
			}
			result, err := session.generate(t.Context(), question, []passageQuote{{ID: 1, Text: tc.quote}})
			if err != nil || result.Status != tc.status {
				t.Fatalf("response %+v, error %v", result, err)
			}
			if tc.status == "answered" && (len(result.Sources) != 1 || result.Sources[0].Text != tc.quote) {
				t.Fatalf("response did not cite the verified quote: %+v", result.Sources)
			}
			if tc.status == "insufficient_evidence" && len(result.Sources) != 0 {
				t.Fatalf("abstention returned citations: %+v", result.Sources)
			}
		})
	}
}

func TestClosedTranscriptQuestionAbstainsWithoutSelectedEvidence(t *testing.T) {
	const question = "¿Se retransmite la actividad?"
	start, end := int64(0), int64(4000)
	service := Service{
		Search: testSearcher{{ResourceID: "audio", ContentType: "audio/mpeg", StartMS: &start, EndMS: &end,
			FragmentID: "fragment", Text: "La actividad se celebra a las cinco en la sala dos."}},
		Ranker: testRanker(func(string, []string) ([]int, error) { return []int{0}, nil }),
		Chat: testChat(func(_ []Message, schema json.RawMessage) Message {
			if string(schema) != quotesSchema {
				t.Fatalf("generated an answer without selecting evidence: %s", schema)
			}
			return Message{Content: `{"quotes":[]}`}
		}),
	}
	result, err := service.Query(t.Context(), "tenant", question, "audio")
	if err != nil || result.Status != "insufficient_evidence" || len(result.Sources) != 0 {
		t.Fatalf("response %+v, error %v", result, err)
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

type testAllRanker struct{ testRanker }

func TestScopedAudioRetainsTranscriptWhenRerankerRejectsAll(t *testing.T) {
	start, end := int64(0), int64(4000)
	for _, scope := range []string{"audio", ""} {
		session := querySession{resourceID: scope, service: &Service{
			Search: testSearcher{{ResourceID: "audio", FragmentID: "transcript", ContentType: "audio/flac", StartMS: &start, EndMS: &end, Text: "La pista cerró durante tres horas."}},
			Ranker: testRanker(func(string, []string) ([]int, error) { return nil, nil }),
		}}
		hits, err := session.retrieve(t.Context(), "¿Cuánto duró el cierre?")
		if err != nil || (scope != "") != (len(hits) == 1) {
			t.Fatalf("scope %q: found %d fragments, error %v", scope, len(hits), err)
		}
	}
}

func (r testAllRanker) Rank(context.Context, string, []string) ([]int, error) {
	return []int{0}, nil
}

func (r testAllRanker) RankAll(_ context.Context, question string, texts []string) ([]int, error) {
	return r.testRanker(question, texts)
}

func TestRetrieveKeepsComplementaryLowScorePassage(t *testing.T) {
	session := querySession{service: &Service{
		Search: testSearcher{
			{FragmentID: "metric", Text: "margen directo: 42"},
			{FragmentID: "period", Text: "octubre-diciembre"},
		},
		Ranker: testAllRanker{testRanker(func(string, []string) ([]int, error) {
			return []int{0, 1}, nil
		})},
	}}
	got, err := session.retrieve(t.Context(), "margen directo de octubre-diciembre")
	if err != nil || len(got) != 2 || got[1].FragmentID != "period" {
		t.Fatalf("missing complementary period: %+v, %v", got, err)
	}
}

func TestScopedDirectMarginKeepsComplementaryTable(t *testing.T) {
	session := querySession{resourceID: "report", service: &Service{
		Search: testSearcher{
			{ResourceID: "report", FragmentID: "formula", Text: "El margen directo se calcula como ingresos menos costes directos."},
			{ResourceID: "report", FragmentID: "table", Text: "| Octubre-diciembre | 132.000 | 73.000 |"},
		},
		Ranker: testAllRanker{testRanker(func(string, []string) ([]int, error) { return []int{0, 1}, nil })},
	}}
	got, err := session.retrieve(t.Context(), "margen directo de octubre-diciembre")
	if err != nil || len(got) != 2 || got[1].FragmentID != "table" {
		t.Fatalf("missing scoped table: %+v, %v", got, err)
	}
}

func TestRetrieveKeepsFinalQuarterOfTable(t *testing.T) {
	const row = "| Octubre-diciembre | 132.000 | 73.000 |"
	table := "| Trimestre | Ingresos | Costes directos |\n" + strings.Repeat("| Enero-marzo | 84.000 | 49.500 |\n", 20) + row
	if len([]rune(table)) <= 700 || len([]rune(table)) > maxExcerpt {
		t.Fatalf("test table length %d does not exercise excerpt boundary", len([]rune(table)))
	}
	session := querySession{resourceID: "report", service: &Service{
		Search: testSearcher{{ResourceID: "report", FragmentID: "table", Text: table}},
		Ranker: testRanker(func(string, []string) ([]int, error) { return []int{0}, nil }),
	}}
	got, err := session.retrieve(t.Context(), "margen directo de octubre-diciembre")
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Text, row) {
		t.Fatalf("final quarter was omitted: count=%d, error=%v", len(got), err)
	}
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

func TestQueryRetriesMalformedEvidenceSelectionWithSchema(t *testing.T) {
	calls := 0
	service := Service{
		Search: testSearcher{{FragmentID: "row", Text: "margen_directo: 42"}},
		Ranker: testRanker(func(string, []string) ([]int, error) { return []int{0}, nil }),
		Chat: testChat(func(_ []Message, schema json.RawMessage) Message {
			calls++
			if string(schema) != quotesSchema {
				t.Fatalf("unexpected schema: %s", schema)
			}
			if calls == 1 {
				return Message{Content: ""}
			}
			return Message{Content: `{"quotes":[]}`}
		}),
	}
	got, err := service.Query(t.Context(), "prueba-csv", "¿Cuál fue el margen directo?", "")
	if err != nil || got.Status != "insufficient_evidence" || calls != 2 {
		t.Fatalf("query result %+v, calls=%d, error=%v", got, calls, err)
	}
}

func TestUnscopedRetrieveCollapsesIdenticalPassages(t *testing.T) {
	session := querySession{service: &Service{
		Search: testSearcher{
			{ResourceID: "first", FragmentID: "a", Text: "margen_directo: 42"},
			{ResourceID: "second", FragmentID: "b", Text: "margen_directo: 42"},
			{ResourceID: "second", FragmentID: "c", Text: "periodo: octubre-diciembre"},
		},
		Ranker: testRanker(func(_ string, texts []string) ([]int, error) {
			if len(texts) != 2 {
				t.Fatalf("reranker received %d passages, want 2", len(texts))
			}
			return []int{0, 1}, nil
		}),
	}}
	got, err := session.retrieve(t.Context(), "¿Cuál fue el margen directo de octubre-diciembre?")
	if err != nil || len(got) != 2 || got[0].ResourceID != "first" || got[1].FragmentID != "c" {
		t.Fatalf("unexpected evidence: %+v, %v", got, err)
	}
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
