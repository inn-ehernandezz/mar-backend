package rag

import (
	"fmt"
	"strconv"
	"strings"
)

// directMarginFromTable calculates a requested quarterly margin only when the
// retrieved report states both the formula and the matching table row.
func directMarginFromTable(question string, passages []evidence) (Response, bool) {
	if !strings.Contains(strings.ToLower(question), "margen directo") {
		return Response{}, false
	}
	var result Response
	matched := false
	for _, table := range passages {
		period, income, cost, ok := matchingMarginRow(question, table.Text)
		if !ok {
			continue
		}
		matched = true
		var formula *Source
		for i := range passages {
			candidate := &passages[i]
			if candidate.ResourceID == table.ResourceID &&
				strings.Contains(strings.ToLower(candidate.Text), "margen directo se calcula como ingresos menos costes directos") {
				formula = &candidate.Source
				break
			}
		}
		if formula == nil || income < cost {
			return insufficient(), true
		}
		answer := fmt.Sprintf("El margen directo de %s fue de %s €.", period, formatEuroInteger(income-cost))
		if result.Status != "" && result.Answer != answer {
			return insufficient(), true
		}
		result = Response{Status: "answered", Answer: answer, Sources: []Source{table.Source, *formula}}
	}
	if matched {
		return result, true
	}
	return Response{}, false
}

func matchingMarginRow(question, table string) (string, int64, int64, bool) {
	lines := strings.Split(table, "\n")
	if len(lines) < 3 {
		return "", 0, 0, false
	}
	head := tableCells(lines[0])
	periodCol, incomeCol, costCol := -1, -1, -1
	for i, cell := range head {
		label := strings.ToLower(strings.Trim(cell, "* "))
		switch {
		case label == "trimestre":
			periodCol = i
		case strings.HasPrefix(label, "ingresos"):
			incomeCol = i
		case strings.HasPrefix(label, "costes directos"):
			costCol = i
		}
	}
	if periodCol < 0 || incomeCol < 0 || costCol < 0 {
		return "", 0, 0, false
	}
	for _, line := range lines[2:] {
		cells := tableCells(line)
		if len(cells) <= max(periodCol, incomeCol, costCol) {
			continue
		}
		period := strings.TrimSpace(cells[periodCol])
		if period == "" || !strings.Contains(strings.ToLower(question), strings.ToLower(period)) {
			continue
		}
		income, incomeOK := parseEuroInteger(cells[incomeCol])
		cost, costOK := parseEuroInteger(cells[costCol])
		if incomeOK && costOK {
			return period, income, cost, true
		}
	}
	return "", 0, 0, false
}

func tableCells(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return nil
	}
	parts := strings.Split(strings.Trim(line, "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func parseEuroInteger(value string) (int64, bool) {
	value = strings.ReplaceAll(strings.TrimSpace(value), ".", "")
	if value == "" {
		return 0, false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return 0, false
		}
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	return parsed, err == nil
}

func formatEuroInteger(value int64) string {
	digits := strconv.FormatInt(value, 10)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "." + digits[i:]
	}
	return digits
}
