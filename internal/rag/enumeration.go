package rag

import "strings"

var namedCounts = map[string]int{
	"dos": 2, "tres": 3, "cuatro": 4, "cinco": 5,
	"seis": 6, "siete": 7, "ocho": 8,
}

func enumeratedAnswerComplete(question, answer string) bool {
	q := strings.ToLower(question)
	if !strings.Contains(q, "qué ") && !strings.Contains(q, "cuáles ") {
		return true
	}
	count := 0
	for word, value := range namedCounts {
		if strings.Contains(q, " "+word+" ") {
			count = value
			break
		}
	}
	if count == 0 {
		return true
	}
	a := strings.ToLower(answer)
	separators := strings.Count(a, ",") + strings.Count(a, ";") + strings.Count(a, " y ") + strings.Count(a, "\n")
	return separators >= count-1
}
