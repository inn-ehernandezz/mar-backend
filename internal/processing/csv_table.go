package processing

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"mar-backend/internal/storage"
)

const (
	maxQueryCSVBytes   = 2 << 20
	maxQueryCSVRows    = 10000
	maxQueryCSVColumns = 64
)

// CSVTable holds the original records of an indexed CSV in header order.
type CSVTable struct {
	Resource storage.Resource
	Headers  []string
	Rows     [][]string
}

// ReadCSVTable loads a bounded, tenant-scoped CSV for complete-table operations.
// The boolean identifies a processed CSV even if it exceeds the query limits.
func (p *Pipeline) ReadCSVTable(ctx context.Context, tenant, resourceID string) (CSVTable, bool, error) {
	if err := storage.ValidateTenantID(tenant); err != nil {
		return CSVTable{}, false, err
	}
	resource, err := p.Resources.Get(ctx, tenant, resourceID)
	if errors.Is(err, storage.ErrNotFound) {
		return CSVTable{}, false, nil
	}
	if err != nil {
		return CSVTable{}, false, fmt.Errorf("load CSV resource: %w", err)
	}
	if resource.TenantID != tenant {
		return CSVTable{}, false, storage.ErrTenantMismatch
	}
	if resource.Status != storage.ResourceProcessed || TextContentType(resource.FileName, resource.ContentType) != "text/csv" {
		return CSVTable{}, false, nil
	}
	if resource.FileSize > maxQueryCSVBytes {
		return CSVTable{}, true, nil
	}
	object, err := storage.OpenOriginal(ctx, p.Originals, p.Objects, p.RawContainer, resource)
	if err != nil {
		return CSVTable{}, true, fmt.Errorf("open original CSV: %w", err)
	}
	defer object.Body.Close()
	data, err := io.ReadAll(io.LimitReader(object.Body, maxQueryCSVBytes+1))
	if err != nil {
		return CSVTable{}, true, fmt.Errorf("read original CSV: %w", err)
	}
	if len(data) > maxQueryCSVBytes || !utf8.Valid(data) {
		return CSVTable{}, true, nil
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data), "\uFEFF")))
	headers, err := reader.Read()
	if err != nil || len(headers) > maxQueryCSVColumns {
		return CSVTable{}, true, nil
	}
	for i := range headers {
		headers[i] = strings.TrimSpace(headers[i])
		if headers[i] == "" || len(headers[i]) > 120 || slices.Contains(headers[:i], headers[i]) {
			return CSVTable{}, true, nil
		}
	}
	table := CSVTable{Resource: resource, Headers: headers}
	for {
		if err := ctx.Err(); err != nil {
			return CSVTable{}, true, err
		}
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return table, true, nil
		}
		if err != nil || len(table.Rows) == maxQueryCSVRows {
			return CSVTable{}, true, nil
		}
		table.Rows = append(table.Rows, row)
	}
}
