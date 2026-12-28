package app

import (
	"context"
	"database/sql"
	"kino/internal/store/sqlite"
)

type LibraryService struct{ DB *sql.DB }

func (s LibraryService) Create(ctx context.Context, name, kind, root string) (sqlite.Library, error) {
	return sqlite.CreateLibrary(ctx, s.DB, name, kind, root)
}
func (s LibraryService) Get(ctx context.Context, id string) (sqlite.Library, error) {
	return sqlite.GetLibrary(ctx, s.DB, id)
}
func (s LibraryService) List(ctx context.Context) ([]sqlite.Library, error) {
	return sqlite.ListLibraries(ctx, s.DB)
}
func (s LibraryService) Delete(ctx context.Context, id string) error {
	return sqlite.DeleteLibrary(ctx, s.DB, id)
}
func (s LibraryService) ListCatalog(ctx context.Context, id string) ([]sqlite.AdminCatalogEntry, error) {
	return sqlite.ListAdminCatalog(ctx, s.DB, id)
}
