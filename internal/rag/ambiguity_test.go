package rag

import (
	"encoding/json"
	"strings"
	"testing"

	"mar-backend/internal/processing"
)

func TestGenericServiceQuestionAsksForDocumentWhenSearchFindsDifferentFiles(t *testing.T) {
	service := Service{Search: testSearcher{
		{ResourceID: "pdf", FileName: "festival.pdf", FragmentID: "one", Text: "Municipios del festival."},
		{ResourceID: "docx", FileName: "operativo.docx", FragmentID: "two", Text: "Municipios de la cooperativa."},
	}}
	got, err := service.Query(t.Context(), "tenant", "¿Qué cuatro municipios cubrió el servicio?", "")
	if err != nil || got.Status != "insufficient_evidence" || !strings.Contains(got.Answer, "varios documentos") || len(got.Sources) != 0 {
		t.Fatalf("ambiguous query was answered: %+v, %v", got, err)
	}
}

func TestGenericAnnualIncomeAsksForDocument(t *testing.T) {
	service := Service{Search: testSearcher{
		{ResourceID: "pdf", FileName: "festival.pdf", Text: "Ingresos anuales del festival."},
		{ResourceID: "docx", FileName: "operativo.docx", Text: "Ingresos anuales de la cooperativa."},
	}}
	got, err := service.Query(t.Context(), "tenant", "¿Cuáles fueron los ingresos anuales?", "")
	if err != nil || got.Status != "insufficient_evidence" || !strings.Contains(got.Answer, "varios documentos") {
		t.Fatalf("generic annual income selected a document: %+v, %v", got, err)
	}
}

func TestSpecificEntityInQuestionIsNotGeneric(t *testing.T) {
	if namesSpecificEntity("¿Cuáles fueron los ingresos anuales?") || !namesSpecificEntity("¿Cuáles fueron los ingresos de Biblioteca Horizonte?") {
		t.Fatal("named entity detection did not distinguish generic and specific questions")
	}
}

func TestSameNamedUploadsAreNotDocumentAmbiguity(t *testing.T) {
	hits := []processing.Result{{FileName: "report.docx"}, {FileName: "report.docx"}}
	if hasDistinctDocuments(hits) {
		t.Fatal("identical filenames were treated as different documents")
	}
}

func TestGenerateRetriesIncompleteEnumeration(t *testing.T) {
	const passage = "En 2025 trabajó en Alicante, Elche, Orihuela y Alcoy."
	turns := 0
	session := querySession{sources: []Source{{ResourceID: "doc", FragmentID: "one", Text: passage}}, service: &Service{
		Chat: testChat(func(messages []Message, schema json.RawMessage) Message {
			if string(schema) == verificationSchema {
				return Message{Content: `{"reason":"La respuesta enumera los cuatro municipios de la fuente.","supported":true}`}
			}
			turns++
			if turns == 1 {
				return Message{Content: `{"answer":"Cubrió cuatro municipios.","source_ids":[1]}`}
			}
			if !strings.Contains(messages[0].Content, "enumera todos los nombres") {
				t.Fatal("the retry did not ask for the names")
			}
			return Message{Content: `{"answer":"Alicante, Elche, Orihuela y Alcoy.","source_ids":[1]}`}
		}),
	}}
	got, err := session.generate(t.Context(), "¿Qué cuatro municipios cubrió el servicio?", []passageQuote{{ID: 1, Text: passage}})
	if err != nil || got.Status != "answered" || turns != 2 || !strings.Contains(got.Answer, "Alcoy") {
		t.Fatalf("incomplete enumeration: %+v, turns=%d, %v", got, turns, err)
	}
}
