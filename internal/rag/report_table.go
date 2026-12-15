package rag

import (
	"math/big"
	"regexp"
	"slices"
	"strings"

	"mar-backend/internal/processing"
)

type reportTableQuery struct {
	column string
	top    bool
	year   string
}

var reportYearQuestion = regexp.MustCompile(`^(?:cuantos ingresos se facturaron durante|what was the annual revenue in) ([0-9]{4})$`)
var reportNarrativeRow = regexp.MustCompile(`(?i)^([^:]{1,28}):[^.]*?([0-9][0-9.,]*)\s*€\s+de\s+ingresos,\s*([0-9][0-9.,]*)\s*€\s+de\s+costes( directos)?\.?$`)
var groupedSpanishAmount = regexp.MustCompile(`^[+-]?[0-9]{1,3}(?:\.[0-9]{3})+(?:,[0-9]+)?$`)
var groupedEnglishAmount = regexp.MustCompile(`^[+-]?[0-9]{1,3}(?:,[0-9]{3})+(?:\.[0-9]+)?$`)

var revenueQuestion = regexp.MustCompile(`\b(?:ingreso|ingresos|facturo|facturacion|revenue)\b`)
var revenueLocation = regexp.MustCompile(`\b(?:en|in) ([a-z][a-z ]*?)(?: (?:en|in) [0-9]{4})?$`)
var reportCoverage = regexp.MustCompile(`\b(?:sede en|cubrio|opera en|municipios de|based in|served) (.+)$`)
var noMunicipalRevenue = regexp.MustCompile(`\b(?:no (?:recoge|incluye|detalla|desglosa|publica|informa)|does not (?:include|report|provide))\b.*\b(?:ingresos por municipio|facturacion por municipio|revenue by municipality|municipal revenue breakdown)\b`)
var reportContrast = regexp.MustCompile(`\b(?:pero|aunque|sino|but|however)\b`)

func municipalRevenueRequest(question string) (location string, eligible bool) {
	normalized := normalizeTableQuery(question)
	if !revenueQuestion.MatchString(normalized) {
		return "", false
	}
	if containsPhrase(normalized, "por municipio", "by municipality") {
		return "", true
	}
	match := revenueLocation.FindStringSubmatch(normalized)
	if match == nil {
		return "", false
	}
	return match[1], true
}

func reportExcludesMunicipalRevenue(location string, fragments []processing.Result) bool {
	declaredAbsent, geographicScope := false, location == ""
	for _, fragment := range fragments {
		for _, sentence := range sentences(fragment.Text) {
			normalized := normalizeTableQuery(sentence)
			if slices.ContainsFunc(reportContrast.Split(normalized, -1), noMunicipalRevenue.MatchString) {
				declaredAbsent = true
			}
			if !geographicScope {
				coverage := reportCoverage.FindStringSubmatch(normalized)
				if coverage != nil && strings.Contains(" "+coverage[1]+" ", " "+location+" ") {
					geographicScope = true
				}
			}
			if declaredAbsent && geographicScope {
				return true
			}
		}
	}
	return false
}

func planReportTable(question string) (reportTableQuery, bool) {
	q := normalizeTableQuery(question)
	if match := reportYearQuestion.FindStringSubmatch(q); match != nil {
		return reportTableQuery{column: "revenue", year: match[1]}, true
	}
	switch q {
	case "cuales fueron los ingresos anuales", "what was the annual revenue":
		return reportTableQuery{column: "revenue"}, true
	case "cuales fueron los costes directos anuales", "what were the annual direct costs":
		return reportTableQuery{column: "direct costs"}, true
	case "que trimestre tuvo mayores ingresos", "que trimestre tuvo mas ingresos", "which quarter had the highest revenue":
		return reportTableQuery{column: "revenue", top: true}, true
	default:
		return reportTableQuery{}, false
	}
}

func reportColumn(cell string) string {
	switch normalizeTableQuery(cell) {
	case "trimestre", "quarter":
		return "quarter"
	case "ingresos", "ingresos eur", "revenue", "revenue eur":
		return "revenue"
	case "costes directos", "costes directos eur", "direct costs", "direct costs eur":
		return "direct costs"
	}
	return ""
}

func reportQuarter(cell string) int {
	switch normalizeTableQuery(cell) {
	case "enero marzo", "january march", "q1":
		return 1
	case "abril junio", "april june", "q2":
		return 2
	case "julio septiembre", "july september", "q3":
		return 3
	case "octubre diciembre", "october december", "q4":
		return 4
	}
	return 0
}

type reportTableRow struct {
	cells  []string
	source int
}

func calculateReportTable(query reportTableQuery, fragments []processing.Result) (Response, bool) {
	if query.year != "" && (len(fragments) == 0 || !slices.Contains(strings.Fields(normalizeTableQuery(fragments[0].Text)), query.year)) {
		return Response{}, false
	}
	var rows []reportTableRow
	for i, fragment := range fragments {
		for _, line := range strings.Split(fragment.Text, "\n") {
			cells := tableCells(line)
			if len(cells) == 0 && strings.Contains(line, ";") {
				cells = strings.Split(line, ";")
			}
			if len(cells) > 0 && strings.Trim(strings.Join(cells, ""), " -:") == "" {
				continue
			}
			rows = append(rows, reportTableRow{cells: cells, source: i})
		}
	}
	var response Response
	for i, header := range rows {
		quarter := slices.IndexFunc(header.cells, func(label string) bool { return reportColumn(label) == "quarter" })
		metric := slices.IndexFunc(header.cells, func(label string) bool { return reportColumn(label) == query.column })
		if quarter < 0 || metric < 0 {
			continue
		}
		found := summarizeReportRows(query, fragments, rows[i+1:], header, quarter, metric)
		if found.Status != "answered" || (response.Status == "answered" && found.Answer != response.Answer) {
			return insufficient(), true
		}
		response = found
	}
	if response.Status != "" {
		return response, true
	}
	// Some reports present each quarter as a labeled sentence rather than a table.
	// Require all four quarter labels and both explicitly named monetary values.
	var narrative []reportTableRow
	for i, fragment := range fragments {
		for _, line := range strings.Split(fragment.Text, "\n") {
			match := reportNarrativeRow.FindStringSubmatch(strings.Trim(strings.TrimSpace(line), "-* "))
			if match != nil && reportQuarter(match[1]) != 0 && (query.column != "direct costs" || match[4] != "") {
				narrative = append(narrative, reportTableRow{cells: match[1:4], source: i})
			}
		}
	}
	if len(narrative) == 0 {
		return Response{}, false
	}
	metric := 1
	if query.column == "direct costs" {
		metric = 2
	}
	header := reportTableRow{cells: []string{"trimestre", "revenue", "direct costs"}, source: narrative[0].source}
	return summarizeReportRows(query, fragments, narrative, header, 0, metric), true
}

func summarizeReportRows(query reportTableQuery, fragments []processing.Result, rows []reportTableRow, header reportTableRow, period, metric int) Response {
	var values [4]*big.Rat
	var sources []Source
	addSource := func(index int) {
		item := fragments[index]
		if slices.ContainsFunc(sources, func(source Source) bool { return item.FragmentID == source.FragmentID }) {
			return
		}
		sources = append(sources, Source{ResourceID: item.ResourceID, FileName: item.FileName, FragmentID: item.FragmentID,
			ContentType: item.ContentType, Text: item.Text, Section: item.Section, Page: item.Page, Pages: item.Pages, Sheet: item.Sheet, Cells: item.Cells})
	}
	addSource(header.source)
	for _, row := range rows {
		if len(row.cells) != len(header.cells) {
			break
		}
		quarter := reportQuarter(row.cells[period])
		if quarter == 0 {
			break
		}
		if values[quarter-1] != nil {
			return insufficient()
		}
		value := reportNumber(row.cells[metric], normalizeTableQuery(header.cells[period]) == "trimestre")
		if value == nil {
			return insufficient()
		}
		values[quarter-1] = value
		addSource(row.source)
	}

	total := new(big.Rat)
	for _, value := range values {
		if value == nil {
			return insufficient()
		}
		total.Add(total, value)
	}
	answer := reportAmount(total)
	if query.top {
		best := slices.MaxFunc(values[:], func(a, b *big.Rat) int { return a.Cmp(b) })
		var quarters []string
		for i, value := range values {
			if value.Cmp(best) == 0 {
				quarters = append(quarters, []string{"Q1", "Q2", "Q3", "Q4"}[i])
			}
		}
		answer = strings.Join(quarters, ", ") + ": " + reportAmount(best)
	}
	return Response{Status: "answered", Answer: answer, Sources: sources}
}

func reportNumber(cell string, spanish bool) *big.Rat {
	cell = strings.TrimSpace(strings.Trim(strings.TrimSpace(cell), "*"))
	cell = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(cell, "€"), "EUR"))
	if spanish {
		if groupedSpanishAmount.MatchString(cell) {
			cell = strings.ReplaceAll(cell, ".", "")
		}
		cell = strings.ReplaceAll(cell, ",", ".")
	} else if groupedEnglishAmount.MatchString(cell) {
		cell = strings.ReplaceAll(cell, ",", "")
	}
	return csvNumber(cell)
}

func reportAmount(value *big.Rat) string {
	if value.IsInt() {
		return value.Num().String() + " EUR"
	}
	return value.FloatString(2) + " EUR"
}
