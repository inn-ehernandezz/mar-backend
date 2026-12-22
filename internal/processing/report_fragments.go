package processing

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"mar-backend/internal/storage"
)

// ReadReportFragments returns the ordered extraction checkpoint for a scoped report.
func (p *Pipeline) ReadReportFragments(ctx context.Context, tenant, resourceID string) ([]Result, error) {
	if err := storage.ValidateTenantID(tenant); err != nil {
		return nil, err
	}
	if p.Index != nil {
		return p.Index.ReportFragments(ctx, tenant, resourceID)
	}
	resource, err := p.Resources.Get(ctx, tenant, resourceID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load report resource: %w", err)
	}
	if resource.TenantID != tenant {
		return nil, storage.ErrTenantMismatch
	}
	if resource.Status != storage.ResourceProcessed || resource.IndexVersion != p.indexVersion(documentVersion) {
		return nil, nil
	}
	path := checkpointRoot(resource, documentVersion) + "/fragments.json"
	var fragments []Fragment
	found, err := readCheckpoint(ctx, p.Objects, p.DerivedContainer, path, &fragments)
	if err != nil {
		return nil, fmt.Errorf("read report checkpoint: %w", err)
	}
	if !found {
		return nil, nil
	}
	results := make([]Result, len(fragments))
	for i, fragment := range fragments {
		results[i] = Result{
			ResourceID: resource.ResourceID, FileName: resource.FileName, ContentType: resource.ContentType,
			FragmentID: storage.DeterministicPointID("document", resource.TenantID, resource.ResourceID, resource.IndexVersion, strconv.Itoa(i)),
			Text:       fragment.Text, Page: fragment.Page, Pages: fragment.Pages, Section: fragment.Section, Sheet: fragment.Sheet, Cells: fragment.Cells,
		}
	}
	return results, nil
}
