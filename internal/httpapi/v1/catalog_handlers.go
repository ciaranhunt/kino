package v1

import (
	"errors"
	"kino/internal/app"
	"kino/internal/store/sqlite"
	"net/http"
	"strconv"
)

func (a *API) listLibraryItems(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	query := sqlite.CatalogQuery{LibraryID: r.PathValue("libraryID"), Search: r.URL.Query().Get("query"), Cursor: r.URL.Query().Get("cursor"), Limit: 50}
	if len(query.Search) > 200 {
		WriteError(w, 400, "invalid_query", "search query is too long", RequestIDFromContext(r.Context()))
		return
	}
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			WriteError(w, 400, "invalid_query", "limit must be between 1 and 100", RequestIDFromContext(r.Context()))
			return
		}
		query.Limit = limit
	}
	if parent := r.URL.Query().Get("parentId"); parent != "" {
		query.ParentID = &parent
	}
	service := app.CatalogService{DB: a.db}
	var page sqlite.CatalogPage
	var err error
	if r.URL.Query().Get("sort") == "recent" && query.ParentID == nil && query.Search == "" && query.Cursor == "" {
		var entries []sqlite.CatalogEntry
		entries, _, err = service.Select(r.Context(), user, sqlite.CatalogSelection{
			LibraryID: query.LibraryID, Sort: "recent", Descending: true, Limit: query.Limit,
		})
		page.Items = make([]sqlite.MediaItem, 0, len(entries))
		for _, entry := range entries {
			page.Items = append(page.Items, entry.MediaItem)
		}
	} else if query.Search != "" && query.ParentID == nil {
		page, err = service.Search(r.Context(), user, query.LibraryID, query.Search, query.Cursor, query.Limit)
	} else {
		page, err = service.List(r.Context(), user, query)
	}
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "library or parent item not found", RequestIDFromContext(r.Context()))
		return
	}
	if errors.Is(err, sqlite.ErrInvalidCursor) {
		WriteError(w, 400, "invalid_cursor", "catalog cursor is invalid", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read catalog", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 200, page)
}
