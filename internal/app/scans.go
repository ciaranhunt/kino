package app

import (
	"context"
	"database/sql"
	"kino/internal/scanner"
	"kino/internal/store/sqlite"
)

type ScanService struct{ DB *sql.DB }

func (s ScanService) Start(ctx context.Context, library sqlite.Library) (sqlite.Scan, error) {
	scan, err := sqlite.StartScan(ctx, s.DB, library.ID)
	if err != nil {
		return sqlite.Scan{}, err
	}
	go s.run(context.Background(), scan.ID, library)
	return scan, nil
}
func (s ScanService) Get(ctx context.Context, id string) (sqlite.Scan, error) {
	return sqlite.GetScan(ctx, s.DB, id)
}
func (s ScanService) List(ctx context.Context, libraryID string, limit int) ([]sqlite.Scan, error) {
	return sqlite.ListScans(ctx, s.DB, libraryID, limit)
}
func (s ScanService) run(ctx context.Context, scanID string, library sqlite.Library) {
	if err := sqlite.MarkScanRunning(ctx, s.DB, scanID); err != nil {
		return
	}
	items, err := scanner.Scan(ctx, library.RootPath, library.Type)
	if err != nil {
		_ = sqlite.MarkScanFailed(ctx, s.DB, scanID, err.Error())
		return
	}
	_, err = sqlite.ReplaceCatalogAndCompleteScan(ctx, s.DB, library.ID, scanID, items)
	if err != nil {
		_ = sqlite.MarkScanFailed(ctx, s.DB, scanID, err.Error())
		return
	}
}
