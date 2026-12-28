package app

import (
	"context"
	"kino/internal/store/sqlite"
)

func (s CatalogService) Search(ctx context.Context, user sqlite.User, libraryID, query, cursor string, limit int) (sqlite.CatalogPage, error) {
	return s.List(ctx, user, sqlite.CatalogQuery{LibraryID: libraryID, Search: query, Cursor: cursor, Limit: limit})
}
