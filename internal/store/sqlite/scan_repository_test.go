package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"kino/migrations"
)

func TestStartScanAllowsOnlyOneActiveScanPerLibrary(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	library, err := CreateLibrary(context.Background(), store.DB, "Movies", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StartScan(context.Background(), store.DB, library.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := StartScan(context.Background(), store.DB, library.ID); !errors.Is(err, ErrScanActive) {
		t.Fatal("started a second active scan for one library")
	}
}

func TestScanStateTransitionsPersistTimesAndErrors(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	library, err := CreateLibrary(context.Background(), store.DB, "Movies", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scan, err := StartScan(context.Background(), store.DB, library.ID)
	if err != nil {
		t.Fatal(err)
	}
	if scan.Status != "queued" || scan.StartedAt != nil || scan.FinishedAt != nil {
		t.Fatalf("initial scan = %+v", scan)
	}
	if err := MarkScanRunning(context.Background(), store.DB, scan.ID); err != nil {
		t.Fatal(err)
	}
	running, err := GetScan(context.Background(), store.DB, scan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if running.Status != "running" || running.StartedAt == nil {
		t.Fatalf("running scan = %+v", running)
	}
	if err := MarkScanCompleted(context.Background(), store.DB, scan.ID, 4, 2, 1, 1); err != nil {
		t.Fatal(err)
	}
	completed, err := GetScan(context.Background(), store.DB, scan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status != "completed" || completed.FinishedAt == nil || completed.FilesSeen != 4 || completed.ItemsCreated != 2 || completed.ItemsUpdated != 1 || completed.ItemsRemoved != 1 {
		t.Fatalf("completed scan = %+v", completed)
	}
	if err := MarkScanCompleted(context.Background(), store.DB, scan.ID, 0, 0, 0, 0); !errors.Is(err, ErrScanTransition) {
		t.Fatalf("completed scan transitioned again: %v", err)
	}
	if err := MarkScanFailed(context.Background(), store.DB, scan.ID, "late failure"); !errors.Is(err, ErrScanTransition) {
		t.Fatalf("completed scan failed again: %v", err)
	}

	failed, err := StartScan(context.Background(), store.DB, library.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkScanFailed(context.Background(), store.DB, failed.ID, "root disappeared"); err != nil {
		t.Fatal(err)
	}
	failed, err = GetScan(context.Background(), store.DB, failed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed.Status != "failed" || failed.FinishedAt == nil || failed.ErrorSummary != "root disappeared" {
		t.Fatalf("failed scan = %+v", failed)
	}
	if err := MarkScanFailed(context.Background(), store.DB, failed.ID, "again"); !errors.Is(err, ErrScanTransition) {
		t.Fatalf("failed scan transitioned again: %v", err)
	}
	if err := MarkScanCompleted(context.Background(), store.DB, failed.ID, 0, 0, 0, 0); !errors.Is(err, ErrScanTransition) {
		t.Fatalf("failed scan completed again: %v", err)
	}
	runningFailure, err := StartScan(context.Background(), store.DB, library.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkScanRunning(context.Background(), store.DB, runningFailure.ID); err != nil {
		t.Fatal(err)
	}
	if err := MarkScanFailed(context.Background(), store.DB, runningFailure.ID, "permission denied"); err != nil {
		t.Fatal(err)
	}
}

func TestListScansReturnsNewestFirstAndHonorsLimit(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	library, err := CreateLibrary(context.Background(), store.DB, "Movies", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"old", "new", "other-library"} {
		libraryID := library.ID
		if i == 2 {
			other, createErr := CreateLibrary(context.Background(), store.DB, "Other", "movies", t.TempDir())
			if createErr != nil {
				t.Fatal(createErr)
			}
			libraryID = other.ID
		}
		if _, err := store.DB.Exec("INSERT INTO scans(id,library_id,status,started_at,finished_at,error_summary) VALUES(?,?,?,?,?,?)", id, libraryID, "failed", time.Now().UTC().Add(time.Duration(i)*time.Minute).Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano), "problem"); err != nil {
			t.Fatal(err)
		}
	}
	items, err := ListScans(context.Background(), store.DB, library.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "new" {
		t.Fatalf("limited scans = %+v", items)
	}
	items, err = ListScans(context.Background(), store.DB, library.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "new" || items[1].ID != "old" || items[0].ErrorSummary != "problem" {
		t.Fatalf("scans = %+v", items)
	}
	if _, err := ListScans(context.Background(), store.DB, library.ID, 0); err == nil {
		t.Fatal("accepted zero scan limit")
	}
}

func TestRecoverInterruptedScansReleasesActiveScans(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	queuedLibrary, err := CreateLibrary(context.Background(), store.DB, "Queued", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runningLibrary, err := CreateLibrary(context.Background(), store.DB, "Running", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	terminalLibrary, err := CreateLibrary(context.Background(), store.DB, "Terminal", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	queued, err := StartScan(context.Background(), store.DB, queuedLibrary.ID)
	if err != nil {
		t.Fatal(err)
	}
	running, err := StartScan(context.Background(), store.DB, runningLibrary.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkScanRunning(context.Background(), store.DB, running.ID); err != nil {
		t.Fatal(err)
	}
	terminal, err := StartScan(context.Background(), store.DB, terminalLibrary.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkScanFailed(context.Background(), store.DB, terminal.ID, "original failure"); err != nil {
		t.Fatal(err)
	}

	recovered, err := RecoverInterruptedScans(context.Background(), store.DB)
	if err != nil {
		t.Fatal(err)
	}
	if recovered != 2 {
		t.Fatalf("recovered %d scans, want 2", recovered)
	}
	for _, id := range []string{queued.ID, running.ID} {
		scan, err := GetScan(context.Background(), store.DB, id)
		if err != nil {
			t.Fatal(err)
		}
		if scan.Status != "failed" || scan.FinishedAt == nil || scan.ErrorSummary != interruptedScanSummary {
			t.Fatalf("recovered scan = %+v", scan)
		}
	}
	terminalAfter, err := GetScan(context.Background(), store.DB, terminal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if terminalAfter.Status != "failed" || terminalAfter.ErrorSummary != "original failure" {
		t.Fatalf("terminal scan changed: %+v", terminalAfter)
	}
	next, err := StartScan(context.Background(), store.DB, runningLibrary.ID)
	if err != nil {
		t.Fatalf("library remained blocked after recovery: %v", err)
	}
	if next.Status != "queued" {
		t.Fatalf("new scan = %+v", next)
	}
}
