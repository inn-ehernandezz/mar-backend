package rag

import (
	"fmt"
	"testing"

	"mar-backend/internal/processing"
)

func TestReportTableUsesAllQuartersAndIgnoresBudget(t *testing.T) {
	var fragments []processing.Result
	for i, text := range []string{
		"Trimestre; ingresos; costes directos",
		"Enero-marzo; 38.000 €; 22.000 €",
		"Abril-junio; 42.000 €; 25.000 €",
		"Julio-septiembre; 46.000 €; 27.000 €",
		"Octubre-diciembre; 50.000 €; 29.000 €",
		"El presupuesto de ingresos fue de 170.000 €.",
	} {
		fragments = append(fragments, processing.Result{ResourceID: "report", FragmentID: fmt.Sprint(i), Text: text})
	}
	for _, tc := range []struct {
		question, want string
	}{
		{"What was the annual revenue?", "176000 EUR"},
		{"What were the annual direct costs?", "103000 EUR"},
		{"Which quarter had the highest revenue?", "Q4: 50000 EUR"},
	} {
		plan, ok := planReportTable(tc.question)
		got, handled := calculateReportTable(plan, fragments)
		if !ok || !handled || got.Status != "answered" || got.Answer != tc.want || len(got.Sources) != 5 {
			t.Fatalf("%q: got %+v, want %q and header plus four rows", tc.question, got, tc.want)
		}
	}
	plan, _ := planReportTable("What was the annual revenue?")
	got, handled := calculateReportTable(plan, fragments[:4])
	if !handled || got.Status != "insufficient_evidence" {
		t.Fatalf("partial table was treated as a complete year: %+v", got)
	}
}

func TestMunicipalRevenueNeedsSeparateFigures(t *testing.T) {
	fragments := []processing.Result{
		{Text: "Biblioteca Horizonte tiene su sede en Valencia. Cubrió Valencia, Mislata, Burjassot y Paterna."},
		{Text: "El presupuesto fue de 56000 €. Los ingresos sumaron 60000 €."},
		{Text: "El documento no recoge emisiones de CO₂, ingresos por municipio ni identidades de clientes individuales."},
	}
	for _, tc := range []struct {
		question  string
		fragments []processing.Result
		want      bool
	}{
		{"¿Cuánto ingresó Biblioteca Horizonte en Valencia?", fragments, true},
		{"¿Cuánto ingresó Biblioteca Horizonte en mislata en 2025?", fragments, true},
		{"¿Cuáles fueron los ingresos por municipio?", fragments, true},
		{"¿Cuáles fueron los ingresos anuales?", fragments, false},
		{"¿Cuáles fueron los ingresos en euros?", fragments, false},
		{"¿Cuánto ingresó Biblioteca Horizonte en Valencia?", fragments[:2], false},
		{"¿Cuánto ingresó Biblioteca Horizonte en Valencia?", []processing.Result{
			{Text: "Sede en Valencia. Ingresó 12000 € en Valencia."},
			{Text: "El documento no incluye emisiones de CO₂, pero sí ingresos por municipio en el anexo."},
		}, false},
	} {
		location, eligible := municipalRevenueRequest(tc.question)
		if got := eligible && reportExcludesMunicipalRevenue(location, tc.fragments); got != tc.want {
			t.Errorf("%q: abstention = %t, want %t", tc.question, got, tc.want)
		}
	}
}
