package rag

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

var salesQueryAccent = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u")

// planSalesCSV recognizes supported questions for a sales table. Unknown
// wording goes through ordinary retrieval without calculating a partial total.
func planSalesCSV(question string) (csvPlan, bool) {
	q := normalizeTableQuery(question)
	plan := csvPlan{Selection: "all"}
	switch q {
	case "cuantas ventas hubo en total", "cuantas ventas hubo", "cuantas ventas se realizaron en total", "how many sales were there", "what was the total number of sales":
		plan.Operation = "count"
	case "cuantas unidades se vendieron", "cuantas unidades se vendieron en total", "how many units were sold", "what was the total number of units sold":
		plan.Operation, plan.Column = "sum", "unidades"
	case "cual fue el importe total vendido aplicando los descuentos", "cuales fueron los ingresos totales", "what was the total revenue after discounts", "what was the total sales revenue":
		plan.Operation, plan.Column = "sum", csvRevenue
	case "que mes tuvo mas ventas", "which month had the most sales":
		plan.Operation, plan.Group, plan.Month, plan.Selection = "count", "fecha", true, "highest"
	case "que mes genero mas ingresos", "which month generated the most revenue":
		plan.Operation, plan.Column, plan.Group, plan.Month, plan.Selection = "sum", csvRevenue, "fecha", true, "highest"
	case "cual fue el producto mas vendido por unidades", "which product sold the most units":
		plan.Operation, plan.Column, plan.Group, plan.Selection = "sum", "unidades", "producto", "highest"
	case "que categoria genero mas ingresos", "which category generated the most revenue":
		plan.Operation, plan.Column, plan.Group, plan.Selection = "sum", csvRevenue, "categoria", "highest"
	case "que ciudad registro mas ventas", "which city had the most sales":
		plan.Operation, plan.Group, plan.Selection = "count", "ciudad", "highest"
	case "que region tuvo el mayor importe vendido", "which region had the highest sales revenue":
		plan.Operation, plan.Column, plan.Group, plan.Selection = "sum", csvRevenue, "region", "highest"
	case "que canal vendio mas unidades", "which channel sold the most units":
		plan.Operation, plan.Column, plan.Group, plan.Selection = "sum", "unidades", "canal", "highest"
	case "cual fue el importe medio por venta en cada canal", "what was the average revenue per sale by channel":
		plan.Operation, plan.Column, plan.Group = "mean", csvRevenue, "canal"
	case "que porcentaje de ventas correspondio a clientes nuevos", "what percentage of sales were to new customers":
		plan.Operation, plan.FilterColumn, plan.FilterValue = "percent", "cliente_tipo", "Nuevo"
	case "los clientes recurrentes compraron mas unidades por venta", "did repeat customers buy more units per sale":
		plan.Operation, plan.Column, plan.Group = "mean", "unidades", "cliente_tipo"
		plan.CompareRepeatCustomers, plan.SpanishAnswer = true, strings.HasPrefix(q, "los clientes")
	case "cual fue el descuento medio aplicado", "what was the average discount":
		plan.Operation, plan.Column = "mean", "descuento_pct"
	case "que producto recibio mas descuentos del 20 %", "que producto recibio mas descuentos del 20%", "which product had the most 20 % discounts", "which product had the most 20% discounts":
		plan.Operation, plan.Group, plan.FilterColumn, plan.FilterValue, plan.Selection = "count", "producto", "descuento_pct", "20", "highest"
	case "cual fue el margen estimado por categoria", "what was the estimated margin by category":
		plan.Operation, plan.Column, plan.Group = "sum", csvMargin, "categoria"
	case "que metodo de pago fue el mas utilizado", "which payment method was used most":
		plan.Operation, plan.Group, plan.Selection = "count", "metodo_pago", "highest"
	case "cual fue el tiempo medio de entrega de las ventas web", "what was the average delivery time for web sales":
		plan.Operation, plan.Column, plan.FilterColumn, plan.FilterValue = "mean", "entrega_dias", "canal", "Web"
	case "que canal tuvo la mayor tasa de devoluciones", "which channel had the highest return rate":
		plan.Operation, plan.Group, plan.FilterColumn, plan.FilterValue, plan.Selection = "percent", "canal", "devuelto", "Si", "highest"
	case "como vario la satisfaccion media entre ventas devueltas y no devueltas", "how did average satisfaction differ between returned and non returned sales":
		plan.Operation, plan.Column, plan.Group = "mean", "satisfaccion_1_5", "devuelto"
	default:
		return csvPlan{}, false
	}
	return plan, true
}

func normalizeTableQuery(question string) string {
	return strings.Join(strings.FieldsFunc(salesQueryAccent.Replace(strings.ToLower(question)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '%'
	}), " ")
}

var salesLookupQuestion = regexp.MustCompile(`^(que producto se vendio en la venta|en que ciudad se realizo la venta|cuantas unidades se vendieron en la venta|que descuento se aplico en la venta|que metodo de pago se uso en la venta|what product was sold in sale|which city was sale made in|how many units were sold in sale|what discount was applied in sale|what payment method was used in sale) ([a-z0-9]+)$`)

func lookupSalesCSV(question string, table processing.CSVTable) (Response, bool) {
	idColumn := slices.Index(table.Headers, "id_venta")
	if idColumn < 0 {
		return Response{}, false
	}
	match := salesLookupQuestion.FindStringSubmatch(normalizeTableQuery(question))
	if match == nil {
		return Response{}, false
	}
	var column string
	switch match[1] {
	case "que producto se vendio en la venta", "what product was sold in sale":
		column = "producto"
	case "en que ciudad se realizo la venta", "which city was sale made in":
		column = "ciudad"
	case "cuantas unidades se vendieron en la venta", "how many units were sold in sale":
		column = "unidades"
	case "que descuento se aplico en la venta", "what discount was applied in sale":
		column = "descuento_pct"
	case "que metodo de pago se uso en la venta", "what payment method was used in sale":
		column = "metodo_pago"
	}
	valueColumn := slices.Index(table.Headers, column)
	if valueColumn < 0 {
		return insufficient(), true
	}
	var found Response
	for i, row := range table.Rows {
		if !strings.EqualFold(row[idColumn], match[2]) {
			continue
		}
		if found.Status != "" || strings.TrimSpace(row[valueColumn]) == "" {
			return insufficient(), true
		}
		resource, value := table.Resource, row[valueColumn]
		if column == "descuento_pct" {
			value += " %"
		}
		cells := fmt.Sprintf("row %d", i+2)
		found = Response{Status: "answered", Answer: value, Sources: []Source{{
			ResourceID: resource.ResourceID, FileName: resource.FileName, ContentType: resource.ContentType,
			FragmentID: storage.DeterministicPointID("mar-csv-row", resource.TenantID, resource.ResourceID, resource.ContentHash, cells, column),
			Cells:      cells, Text: fmt.Sprintf("id_venta: %s | %s: %s", row[idColumn], column, row[valueColumn]),
		}}}
	}
	if found.Status == "" {
		return insufficient(), true
	}
	return found, true
}
