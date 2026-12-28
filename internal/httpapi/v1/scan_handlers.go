package v1

import (
	"errors"
	"kino/internal/app"
	"kino/internal/auth"
	"kino/internal/store/sqlite"
	"net/http"
	"strconv"
)

func (a *API) startScan(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, 403, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	library, err := (app.LibraryService{DB: a.db}).Get(r.Context(), r.PathValue("libraryID"))
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "library not found", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read library", RequestIDFromContext(r.Context()))
		return
	}
	scan, err := (app.ScanService{DB: a.db}).Start(r.Context(), library)
	if errors.Is(err, sqlite.ErrScanActive) {
		WriteError(w, http.StatusConflict, "scan_active", "a scan is already active for this library", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "storage_error", "could not start scan", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 202, scanJSON(scan))
}

func (a *API) listScans(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if _, err := (app.LibraryService{DB: a.db}).Get(r.Context(), r.PathValue("libraryID")); errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, http.StatusNotFound, "not_found", "library not found", RequestIDFromContext(r.Context()))
		return
	} else if err != nil {
		WriteError(w, http.StatusInternalServerError, "storage_error", "could not read library", RequestIDFromContext(r.Context()))
		return
	}
	limit := 20
	if value := r.URL.Query().Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 100 {
			WriteError(w, http.StatusBadRequest, "invalid_query", "limit must be between 1 and 100", RequestIDFromContext(r.Context()))
			return
		}
		limit = parsed
	}
	scans, err := (app.ScanService{DB: a.db}).List(r.Context(), r.PathValue("libraryID"), limit)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "storage_error", "could not list scans", RequestIDFromContext(r.Context()))
		return
	}
	items := make([]map[string]any, 0, len(scans))
	for _, scan := range scans {
		items = append(items, scanJSON(scan))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (a *API) getScan(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	scan, err := (app.ScanService{DB: a.db}).Get(r.Context(), r.PathValue("scanID"))
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "scan not found", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read scan", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 200, scanJSON(scan))
}
func scanJSON(scan sqlite.Scan) map[string]any {
	return map[string]any{
		"id": scan.ID, "libraryId": scan.LibraryID, "status": scan.Status,
		"startedAt": scan.StartedAt, "finishedAt": scan.FinishedAt,
		"filesSeen": scan.FilesSeen, "itemsCreated": scan.ItemsCreated,
		"itemsUpdated": scan.ItemsUpdated, "itemsRemoved": scan.ItemsRemoved,
		"errorSummary": nullableScanError(scan.ErrorSummary),
	}
}

func nullableScanError(summary string) any {
	if summary == "" {
		return nil
	}
	return summary
}
