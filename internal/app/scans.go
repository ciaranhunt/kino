package app

import (
	"context"
	"database/sql"
	"errors"

	"kino/internal/scanner"
	"kino/internal/store/sqlite"
)

type ScanService struct{ DB *sql.DB }

func (s ScanService) Start(ctx context.Context, library sqlite.Library) (sqlite.Scan, error) {
	scan, err := sqlite.StartScan(ctx, s.DB, library.ID)
	if err != nil {
		return sqlite.Scan{}, err
	}
	go s.run(context.Background(), scan.ID, library, false)
	return scan, nil
}

func (s ScanService) Get(ctx context.Context, id string) (sqlite.Scan, error) {
	return sqlite.GetScan(ctx, s.DB, id)
}

func (s ScanService) List(ctx context.Context, libraryID string, limit int) ([]sqlite.Scan, error) {
	return sqlite.ListScans(ctx, s.DB, libraryID, limit)
}

func (s ScanService) run(ctx context.Context, scanID string, library sqlite.Library, automatic bool) error {
	err := sqlite.MarkScanRunning(ctx, s.DB, scanID)
	if err == nil {
		err = s.publishScan(ctx, scanID, library, automatic)
	}
	if err != nil {
		// A shutdown can cancel the walk before the failed status is recorded.
		if markErr := sqlite.MarkScanFailed(context.WithoutCancel(ctx), s.DB, scanID, err.Error()); markErr != nil {
			return errors.Join(err, markErr)
		}
	}
	return err
}

func (s ScanService) publishScan(ctx context.Context, scanID string, library sqlite.Library, automatic bool) error {
	items, err := scanner.Scan(ctx, library.RootPath, library.Type)
	if err != nil {
		return err
	}
	if automatic {
		_, err = sqlite.PublishRefreshScan(ctx, s.DB, library.ID, scanID, items)
		return err
	}
	_, err = sqlite.ReplaceCatalogAndCompleteScan(ctx, s.DB, library.ID, scanID, items)
	return err
}
