package rag

import (
	"strings"
	"unicode"

	"mar-backend/internal/processing"
)

func namesSpecificEntity(question string) bool {
	var previousCapitalized bool
	for _, field := range strings.Fields(question) {
		word := strings.TrimFunc(field, func(r rune) bool { return !unicode.IsLetter(r) })
		runes := []rune(word)
		capitalized := len(runes) > 0 && unicode.IsUpper(runes[0])
		if previousCapitalized && capitalized {
			return true
		}
		previousCapitalized = capitalized
	}
	return false
}

func hasDistinctDocuments(hits []processing.Result) bool {
	var first string
	for _, hit := range hits[:min(len(hits), 10)] {
		name := strings.TrimSpace(strings.ToLower(hit.FileName))
		if name == "" {
			continue
		}
		if first == "" {
			first = name
		} else if name != first {
			return true
		}
	}
	return false
}
