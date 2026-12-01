package rag

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"mar-backend/internal/documents"
	"mar-backend/internal/storage"
)

func (s *Service) queryOriginalPhoto(ctx context.Context, tenant, resourceID, question string) (Response, bool, error) {
	resource, err := s.Photos.Resources.Get(ctx, tenant, resourceID)
	if errors.Is(err, storage.ErrNotFound) {
		return insufficient(), true, nil
	}
	if err != nil {
		return Response{}, true, err
	}
	if !documents.SupportedImage(resource.ContentType) {
		return Response{}, false, nil
	}
	words := strings.FieldsFunc(strings.ToLower(question), func(r rune) bool { return !unicode.IsLetter(r) })
	english := strings.HasPrefix(strings.ToLower(question), "how ") ||
		slices.ContainsFunc(words, func(word string) bool {
			return slices.Contains([]string{"what", "where", "which", "does", "is", "the"}, word)
		})
	unknown := insufficient()
	if english {
		unknown.Answer = "The photo does not provide enough evidence to answer."
	}
	if resource.Status != storage.ResourceProcessed {
		return unknown, true, nil
	}
	// This model did not reliably count individual objects in a crowded scene.
	if strings.Contains(strings.ToLower(question), "how many ") || slices.ContainsFunc(words, func(word string) bool {
		return slices.Contains([]string{"cuántos", "cuántas", "cuantos", "cuantas"}, word)
	}) {
		return unknown, true, nil
	}
	region := imageRegion(question)
	if region == "" && (slices.Contains(words, "ventana") || slices.Contains(words, "window")) &&
		(slices.Contains(words, "qué") || slices.Contains(words, "que") || slices.Contains(words, "what")) {
		unknown.Answer = "¿A qué ventana te refieres? Indica, por ejemplo, si está arriba a la derecha o arriba a la izquierda."
		if english {
			unknown.Answer = "Which window do you mean? For example, the upper-right or upper-left window?"
		}
		return unknown, true, nil
	}
	var contextText string
	if asksImageLocation(question) && region == "" {
		hits, err := s.Search.Search(ctx, tenant, question, resourceID, 4)
		if err != nil {
			return Response{}, true, err
		}
		var observations []string
		for _, hit := range hits {
			if strings.HasPrefix(hit.Section, "Descripción de la imagen") {
				observations = append(observations, hit.Text)
			}
		}
		contextText = truncate(strings.Join(observations, " "), 480)
	}
	observation, err := s.Photos.InspectPhoto(ctx, resource, question, region, contextText)
	if err != nil {
		return Response{}, true, fmt.Errorf("análisis de la foto original: %w", err)
	}
	if strings.TrimSpace(observation.Answer) == "" || strings.TrimSpace(observation.Observation) == "" {
		return unknown, true, nil
	}
	section := "Observación de la foto original"
	if region != "" {
		section += " · " + region
	}
	const check = `Decide si la observación respalda la respuesta breve a la pregunta. La zona indicada es el recorte real de la foto. Acepta equivalencias y traducciones. Para preguntas de presencia basta con que la observación identifique el objeto. Rechaza datos ausentes o contradictorios. Devuelve reason y supported.`
	supported, err := s.verify(ctx, check, question, observation.Answer, []string{section + "\n" + observation.Observation})
	if err != nil {
		return Response{}, true, fmt.Errorf("verificación de la observación visual: %w", err)
	}
	if !supported {
		return unknown, true, nil
	}
	source := Source{
		ResourceID: resource.ResourceID, FileName: resource.FileName, ContentType: resource.ContentType,
		FragmentID: storage.DeterministicPointID("mar-photo-observation", tenant, resourceID, resource.ContentHash, question, region),
		Text:       observation.Observation, Section: section,
	}
	return Response{Status: "answered", Answer: observation.Answer, Sources: []Source{source}}, true, nil
}
