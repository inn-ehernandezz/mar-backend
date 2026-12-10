package rag

import "testing"

func TestDirectMarginFromTable(t *testing.T) {
	const resource = "report"
	passages := []evidence{
		{Source: Source{ResourceID: resource, FragmentID: "formula", Text: "El margen directo se calcula como ingresos menos costes directos."}},
		{Source: Source{ResourceID: resource, FragmentID: "table", Text: "| **Trimestre** | **Ingresos (€)** | **Costes directos (€)** |\n|---|---:|---:|\n| Octubre-diciembre | 132.000 | 73.000 |"}},
	}
	got, handled := directMarginFromTable("¿Cuál fue el margen directo de octubre-diciembre?", passages)
	if !handled || got.Status != "answered" || got.Answer != "El margen directo de Octubre-diciembre fue de 59.000 €." || len(got.Sources) != 2 {
		t.Fatalf("incorrect margin: %+v, handled=%v", got, handled)
	}
}

func TestDirectMarginRequiresFormulaFromSameResource(t *testing.T) {
	passages := []evidence{
		{Source: Source{ResourceID: "other", Text: "El margen directo se calcula como ingresos menos costes directos."}},
		{Source: Source{ResourceID: "report", Text: "| Trimestre | Ingresos (€) | Costes directos (€) |\n|---|---:|---:|\n| Octubre-diciembre | 132.000 | 73.000 |"}},
	}
	got, handled := directMarginFromTable("margen directo de octubre-diciembre", passages)
	if !handled || got.Status != "insufficient_evidence" {
		t.Fatalf("accepted unrelated formula: %+v, handled=%v", got, handled)
	}
}
