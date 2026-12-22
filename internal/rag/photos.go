package rag

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"mar-backend/internal/processing"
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
	if resource.TenantID != tenant {
		return Response{}, true, storage.ErrTenantMismatch
	}
	if !processing.SupportedImage(resource.ContentType) {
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
	region := imageRegion(question)
	if region == "" && (slices.Contains(words, "ventana") || slices.Contains(words, "window")) &&
		(slices.Contains(words, "qué") || slices.Contains(words, "que") || slices.Contains(words, "what")) {
		unknown.Answer = "Which window do you mean? For example, the upper-right or upper-left window?"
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
			if strings.HasPrefix(hit.Section, processing.ImageDescriptionSection) {
				observations = append(observations, hit.Text)
			}
		}
		contextText = truncate(strings.Join(observations, " "), 480)
	}
	done := startQueryStage(ctx, "photo_inspection")
	observation, err := s.Photos.InspectPhoto(ctx, resource, question, region, contextText)
	done()
	if err != nil {
		return Response{}, true, fmt.Errorf("original photo analysis: %w", err)
	}
	if strings.TrimSpace(observation.Answer) == "" || strings.TrimSpace(observation.Observation) == "" {
		return unknown, true, nil
	}
	section := "Original photo observation"
	if label := englishImageRegion(region); label != "" {
		section += " · " + label
	}
	const check = `Decide whether the observation supports the short answer. The indicated region is the actual photo crop. Accept equivalent wording and translations. The observation must identify the requested object. For counts, require separately localized instances that support the exact count. For colors, require the color of the requested object itself. Reject missing or contradictory details. Return reason and supported.`
	supported, err := s.verify(ctx, check, question, observation.Answer, []string{section + "\n" + observation.Observation})
	if err != nil {
		return Response{}, true, fmt.Errorf("visual observation verification: %w", err)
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

func englishImageRegion(region string) string {
	switch region {
	case "superior izquierda":
		return "upper left"
	case "superior derecha":
		return "upper right"
	case "inferior izquierda":
		return "lower left"
	case "inferior derecha":
		return "lower right"
	default:
		return ""
	}
}
