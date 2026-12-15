package rag

import (
	"testing"

	"mar-backend/internal/processing"
	"mar-backend/internal/storage"
)

func TestCalculateCSV(t *testing.T) {
	table := processing.CSVTable{
		Resource: storage.Resource{TenantID: "test-tenant", ResourceID: "sales", FileName: "sales.csv", ContentType: "text/csv"},
		Headers:  []string{"fecha", "canal", "unidades", "precio_unitario_eur", "descuento_pct", "coste_unitario_eur", "devuelto"},
		Rows: [][]string{
			{"2025-01-03", "A", "3", "12.50", "20", "6", "Yes"},
			{"2025-01-09", "A", "2", "7.50", "0", "3", "No"},
			{"2025-02-01", "B", "5", "10", "0", "9", "No"},
		},
	}
	for _, tc := range []struct {
		name string
		plan csvPlan
		want string
	}{
		{"count all records", csvPlan{Operation: "count", Selection: "all"}, "3"},
		{"exact discounted revenue", csvPlan{Operation: "sum", Column: csvRevenue, Selection: "all"}, "95.00 EUR"},
		{"group margins", csvPlan{Operation: "sum", Column: csvMargin, Group: "canal", Selection: "all"}, "A: 21.00 EUR; B: 5.00 EUR"},
		{"ties by units", csvPlan{Operation: "sum", Column: "unidades", Group: "canal", Selection: "highest"}, "A: 5; B: 5"},
		{"month and metric", csvPlan{Operation: "sum", Column: csvRevenue, Group: "fecha", Month: true, Selection: "highest"}, "2025-02: 50.00 EUR"},
		{"filtered mean", csvPlan{Operation: "mean", Column: "unidades", FilterColumn: "canal", FilterValue: "A", Selection: "all"}, "2.50"},
		{"group denominator", csvPlan{Operation: "percent", Group: "canal", FilterColumn: "devuelto", FilterValue: "yes", Selection: "highest"}, "A: 50.00 % (1/2)"},
		{"missing metric", csvPlan{Operation: "sum", Column: "net_profit_after_tax", Selection: "all"}, ""},
		{"unobserved category", csvPlan{Operation: "percent", FilterColumn: "canal", FilterValue: "C", Selection: "all"}, ""},
		{"invalid month column", csvPlan{Operation: "count", Group: "canal", Month: true, Selection: "highest"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := calculateCSV(t.Context(), table, tc.plan)
			if tc.want == "" {
				if got.Status != "insufficient_evidence" || len(got.Sources) != 0 {
					t.Fatalf("unsupported plan returned %+v", got)
				}
				return
			}
			if got.Status != "answered" || got.Answer != tc.want {
				t.Fatalf("result = %+v, want %q", got, tc.want)
			}
			if len(got.Sources) != 1 || got.Sources[0].ResourceID != "sales" || got.Sources[0].Cells != "A1:G4" {
				t.Fatalf("result did not cite the complete CSV range: %+v", got.Sources)
			}
		})
	}
}

func TestCalculateCSVDoesNotSkipInvalidNumbers(t *testing.T) {
	table := processing.CSVTable{Headers: []string{"units"}, Rows: [][]string{{"4"}, {"unknown"}}}
	result := calculateCSV(t.Context(), table, csvPlan{Operation: "sum", Column: "units", Selection: "all"})
	if result.Status != "insufficient_evidence" {
		t.Fatalf("partial total was returned: %+v", result)
	}
}

func TestLookupSalesCSVUsesExactIDAndField(t *testing.T) {
	table := processing.CSVTable{
		Headers: []string{"id_venta", "unidades"},
		Rows:    [][]string{{"V00030", "12"}, {"V0003", "2"}},
	}
	result, handled := lookupSalesCSV("How many units were sold in sale V0003?", table)
	if !handled || result.Answer != "2" || len(result.Sources) != 1 || result.Sources[0].Cells != "row 3" {
		t.Fatalf("exact ID lookup: %+v, handled=%v", result, handled)
	}
	table.Rows = append(table.Rows, []string{"V0003", "5"})
	result, handled = lookupSalesCSV("How many units were sold in sale V0003?", table)
	if !handled || result.Status != "insufficient_evidence" {
		t.Fatalf("duplicate ID was silently selected: %+v", result)
	}
}
