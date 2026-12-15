package rag

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

const (
	csvRevenue = "net_revenue_eur"
	csvMargin  = "estimated_margin_eur"
)

type csvPlan struct {
	Operation              string
	Column                 string
	Group                  string
	Month                  bool
	FilterColumn           string
	FilterValue            string
	Selection              string
	CompareRepeatCustomers bool
	SpanishAnswer          bool
}

func (s *Service) queryCSV(ctx context.Context, tenant, resourceID, question string) (Response, bool, error) {
	plan, aggregate := planSalesCSV(question)
	if !aggregate && !salesLookupQuestion.MatchString(normalizeTableQuery(question)) {
		return Response{}, false, nil
	}
	table, csv, err := s.Tables.ReadCSVTable(ctx, tenant, resourceID)
	if err != nil {
		return Response{}, true, err
	}
	if !csv {
		return Response{}, false, nil
	}
	if len(table.Headers) == 0 {
		if aggregate {
			return insufficient(), true, nil
		}
		return Response{}, false, nil
	}
	if result, handled := lookupSalesCSV(question, table); handled {
		return result, true, nil
	}
	if !aggregate || !slices.Contains(table.Headers, "id_venta") || !slices.Contains(table.Headers, "unidades") {
		return Response{}, false, nil
	}
	return calculateCSV(ctx, table, plan), true, ctx.Err()
}

func csvDerivedColumns(headers []string) []string {
	for _, column := range []string{"unidades", "precio_unitario_eur", "descuento_pct"} {
		if !slices.Contains(headers, column) {
			return nil
		}
	}
	if slices.Contains(headers, "coste_unitario_eur") {
		return []string{csvRevenue, csvMargin}
	}
	return []string{csvRevenue}
}

type csvBucket struct {
	sum     big.Rat
	rows    int64
	matches int64
}

func calculateCSV(ctx context.Context, table processing.CSVTable, plan csvPlan) Response {
	headers := table.Headers
	index := func(name string) int { return slices.Index(headers, name) }
	metric, group, filter := index(plan.Column), index(plan.Group), index(plan.FilterColumn)
	derived := metric < 0 && slices.Contains(csvDerivedColumns(headers), plan.Column)
	if (plan.Group != "" && group < 0) || (plan.Month && group < 0) ||
		(plan.FilterColumn != "" && filter < 0) || (filter >= 0) != (plan.FilterValue != "") ||
		(plan.Selection != "all" && ((plan.Selection != "highest" && plan.Selection != "lowest") || group < 0)) {
		return insufficient()
	}
	switch plan.Operation {
	case "sum", "mean":
		if metric < 0 && !derived {
			return insufficient()
		}
	case "count", "percent":
		if plan.Column != "" || (plan.Operation == "percent" && filter < 0) {
			return insufficient()
		}
	default:
		return insufficient()
	}

	buckets := make(map[string]*csvBucket)
	matched := false
	for _, row := range table.Rows {
		if ctx.Err() != nil {
			return insufficient()
		}
		matches := false
		if filter >= 0 {
			matches = csvFilterMatches(plan, row[filter])
			matched = matched || matches
			if !matches && plan.Operation != "percent" {
				continue
			}
		}
		var key string
		if group >= 0 {
			key = strings.TrimSpace(row[group])
			if key == "" || len(key) > 160 {
				return insufficient()
			}
			if plan.Month {
				date, err := time.Parse(time.DateOnly, key)
				if err != nil {
					return insufficient()
				}
				key = date.Format("2006-01")
			}
		}
		bucket := buckets[key]
		if bucket == nil {
			if len(buckets) == 100 {
				return insufficient()
			}
			bucket = &csvBucket{}
			buckets[key] = bucket
		}
		bucket.rows++
		if plan.Operation == "percent" && matches {
			bucket.matches++
		}
		if metric >= 0 || derived {
			var value *big.Rat
			if derived {
				value = csvSalesValue(row, headers, plan.Column)
			} else {
				value = csvNumber(row[metric])
			}
			if value == nil {
				return insufficient()
			}
			bucket.sum.Add(&bucket.sum, value)
		}
	}
	if len(buckets) == 0 || (filter >= 0 && !matched) {
		return insufficient()
	}
	if plan.CompareRepeatCustomers && (buckets["Nuevo"] == nil || buckets["Recurrente"] == nil) {
		return insufficient()
	}
	return csvResponse(table, plan, buckets)
}

func csvFilterMatches(plan csvPlan, value string) bool {
	if strings.HasSuffix(plan.FilterColumn, "_pct") {
		left, right := csvNumber(value), csvNumber(plan.FilterValue)
		return left != nil && right != nil && left.Cmp(right) == 0
	}
	return strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(plan.FilterValue))
}

var csvDecimal = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?$`)

func csvNumber(text string) *big.Rat {
	text = strings.TrimSpace(text)
	if len(text) > 40 || !csvDecimal.MatchString(text) {
		return nil
	}
	value, _ := new(big.Rat).SetString(text)
	return value
}

func csvSalesValue(row, headers []string, column string) *big.Rat {
	units := csvNumber(row[slices.Index(headers, "unidades")])
	price := csvNumber(row[slices.Index(headers, "precio_unitario_eur")])
	discount := csvNumber(row[slices.Index(headers, "descuento_pct")])
	hundred := big.NewRat(100, 1)
	if units == nil || price == nil || discount == nil || discount.Sign() < 0 || discount.Cmp(hundred) > 0 {
		return nil
	}
	factor := new(big.Rat).Quo(discount, hundred)
	factor.Sub(big.NewRat(1, 1), factor)
	value := new(big.Rat).Mul(units, price)
	value.Mul(value, factor)
	if column == csvMargin {
		cost := csvNumber(row[slices.Index(headers, "coste_unitario_eur")])
		if cost == nil {
			return nil
		}
		value.Sub(value, cost.Mul(units, cost))
	}
	return value
}

func csvResponse(table processing.CSVTable, plan csvPlan, buckets map[string]*csvBucket) Response {
	keys := make([]string, 0, len(buckets))
	for key, bucket := range buckets {
		keys = append(keys, key)
		switch plan.Operation {
		case "count":
			bucket.sum.SetInt64(bucket.rows)
		case "mean":
			bucket.sum.Quo(&bucket.sum, big.NewRat(bucket.rows, 1))
		case "percent":
			bucket.sum.SetFrac64(bucket.matches*100, bucket.rows)
		}
	}
	slices.Sort(keys)
	if plan.Selection != "all" {
		best := &buckets[keys[0]].sum
		for _, key := range keys[1:] {
			value := &buckets[key].sum
			if (plan.Selection == "highest" && value.Cmp(best) > 0) || (plan.Selection == "lowest" && value.Cmp(best) < 0) {
				best = value
			}
		}
		keys = slices.DeleteFunc(keys, func(key string) bool { return buckets[key].sum.Cmp(best) != 0 })
	}
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		bucket := buckets[key]
		value := bucket.sum.FloatString(2)
		switch {
		case plan.Operation == "percent":
			value += fmt.Sprintf(" %% (%d/%d)", bucket.matches, bucket.rows)
		case strings.HasSuffix(plan.Column, "_eur"):
			value += " EUR"
		case strings.HasSuffix(plan.Column, "_pct"):
			value += " %"
		case plan.Column == "entrega_dias":
			value += " d"
		case plan.Column == "satisfaccion_1_5":
			value += "/5"
		case bucket.sum.IsInt():
			value = bucket.sum.Num().String()
		}
		if key != "" {
			value = key + ": " + value
		}
		parts = append(parts, value)
	}
	answer := strings.Join(parts, "; ")
	if plan.CompareRepeatCustomers {
		prefix := "No"
		if buckets["Recurrente"].sum.Cmp(&buckets["Nuevo"].sum) > 0 {
			prefix = "Yes"
			if plan.SpanishAnswer {
				prefix = "Sí"
			}
		}
		answer = prefix + ". " + answer
	}
	resource := table.Resource
	cells := "A1:" + csvColumnName(len(table.Headers)) + strconv.Itoa(len(table.Rows)+1)
	formula := plan.Column
	switch plan.Column {
	case csvRevenue:
		formula = "unidades × precio_unitario_eur × (1 − descuento_pct / 100)"
	case csvMargin:
		formula = "unidades × precio_unitario_eur × (1 − descuento_pct / 100) − unidades × coste_unitario_eur"
	}
	return Response{Status: "answered", Answer: answer, Sources: []Source{{
		ResourceID: resource.ResourceID, FileName: resource.FileName, ContentType: resource.ContentType,
		FragmentID: storage.DeterministicPointID("mar-csv-calculation", resource.TenantID, resource.ResourceID, resource.ContentHash,
			plan.Operation, plan.Column, plan.Group, strconv.FormatBool(plan.Month), plan.FilterColumn, plan.FilterValue, plan.Selection),
		Section: "CSV calculation", Cells: cells,
		Text: fmt.Sprintf("Scanned %d data records. Operation: %s. Metric: %s. Group: %s. Filter: %s %s. Selection: %s.",
			len(table.Rows), plan.Operation, formula, plan.Group, plan.FilterColumn, plan.FilterValue, plan.Selection),
	}}}
}

func csvColumnName(column int) string {
	var name string
	for column > 0 {
		column--
		name = string(rune('A'+column%26)) + name
		column /= 26
	}
	return name
}
