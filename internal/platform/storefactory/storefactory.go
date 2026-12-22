package storefactory

import (
	"fmt"

	"mar-backend/internal/platform/config"
	"mar-backend/internal/storage/blob"
	"mar-backend/internal/storage/table"
)

func New(cfg config.Config) (*blob.Store, *table.Store, error) {
	objects, err := NewBlob(cfg)
	if err != nil {
		return nil, nil, err
	}
	tables, err := NewTable(cfg)
	if err != nil {
		return nil, nil, err
	}
	return objects, tables, nil
}

// NewBlob constructs the object storage adapter.
func NewBlob(cfg config.Config) (*blob.Store, error) {
	objects, err := blob.New(blob.Config{
		ConnectionString: cfg.Blob.ConnectionString,
		Endpoint:         cfg.Blob.Endpoint,
		AccountName:      cfg.Blob.AccountName,
		AccountKey:       cfg.Blob.AccountKey,
		RequestTimeout:   cfg.Blob.RequestTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("object storage: %w", err)
	}
	return objects, nil
}

// NewTable constructs the table storage adapter.
func NewTable(cfg config.Config) (*table.Store, error) {
	tables, err := table.New(table.Config{
		ConnectionString: cfg.Table.ConnectionString,
		Endpoint:         cfg.Table.Endpoint,
		AccountName:      cfg.Table.AccountName,
		AccountKey:       cfg.Table.AccountKey,
		TableResources:   cfg.Table.TableResources,
		TableJobs:        cfg.Table.TableJobs,
		TableSubmissions: cfg.Table.TableSubmissions,
		RequestTimeout:   cfg.Table.RequestTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("table storage: %w", err)
	}
	return tables, nil
}
