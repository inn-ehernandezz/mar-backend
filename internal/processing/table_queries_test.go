package processing

import (
	"errors"
	"testing"

	"mar-backend/internal/storage"
)

func TestTableQueriesRejectInvalidTenantBeforeStorage(t *testing.T) {
	pipeline := &Pipeline{}
	for _, tenant := range []string{"", "invalid/tenant"} {
		if _, _, err := pipeline.ReadCSVTable(t.Context(), tenant, "resource"); !errors.Is(err, storage.ErrInvalidTenant) {
			t.Fatalf("CSV query: expected ErrInvalidTenant, got %v", err)
		}
		if _, err := pipeline.ReadReportFragments(t.Context(), tenant, "resource"); !errors.Is(err, storage.ErrInvalidTenant) {
			t.Fatalf("report query: expected ErrInvalidTenant, got %v", err)
		}
	}
}
