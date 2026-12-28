package app

import (
	"context"
	"database/sql"

	"kino/internal/store/sqlite"
)

type CatalogService struct{ DB *sql.DB }

func (s CatalogService) ListLibraries(ctx context.Context, user sqlite.User) ([]sqlite.Library, error) {
	return (Authorizer{DB: s.DB}).LibrariesForUser(ctx, user)
}
func (s CatalogService) List(ctx context.Context, user sqlite.User, query sqlite.CatalogQuery) (sqlite.CatalogPage, error) {
	if _, err := (Authorizer{DB: s.DB}).RequireLibrary(ctx, user, query.LibraryID); err != nil {
		return sqlite.CatalogPage{}, err
	}
	if query.ParentID != nil {
		parent, err := sqlite.GetMediaItem(ctx, s.DB, *query.ParentID)
		if err != nil {
			return sqlite.CatalogPage{}, err
		}
		if parent.LibraryID != query.LibraryID {
			return sqlite.CatalogPage{}, sqlite.ErrNotFound
		}
	}
	return sqlite.ListCatalog(ctx, s.DB, query)
}
func (s CatalogService) Detail(ctx context.Context, user sqlite.User, id string) (sqlite.MediaItem, error) {
	_, item, err := (Authorizer{DB: s.DB}).RequireItem(ctx, user, id)
	if err != nil {
		return sqlite.MediaItem{}, err
	}
	children, err := sqlite.ListCatalog(ctx, s.DB, sqlite.CatalogQuery{LibraryID: item.LibraryID, ParentID: &item.ID, Limit: 100})
	if err != nil {
		return sqlite.MediaItem{}, err
	}
	item.Children = children.Items
	item.ChildrenNextCursor = children.NextCursor
	return item, nil
}
func (s CatalogService) Files(ctx context.Context, user sqlite.User, id string) ([]sqlite.MediaFilePath, error) {
	current, err := (Authorizer{DB: s.DB}).RequireAdministrator(ctx, user)
	if err != nil {
		return nil, err
	}
	_, item, err := (Authorizer{DB: s.DB}).RequireItem(ctx, current, id)
	if err != nil {
		return nil, err
	}
	return sqlite.ListMediaFiles(ctx, s.DB, item.ID)
}

func (s CatalogService) Library(ctx context.Context, user sqlite.User, id string) (sqlite.Library, error) {
	if _, err := (Authorizer{DB: s.DB}).RequireLibrary(ctx, user, id); err != nil {
		return sqlite.Library{}, err
	}
	return sqlite.GetLibrary(ctx, s.DB, id)
}

// Select applies catalog access rules to offset-based queries used by clients.
func (s CatalogService) Select(ctx context.Context, user sqlite.User, query sqlite.CatalogSelection) ([]sqlite.CatalogEntry, int, error) {
	authorizer := Authorizer{DB: s.DB}
	current, err := authorizer.CurrentUser(ctx, user.ID)
	if err != nil {
		return nil, 0, err
	}
	if query.ParentID != "" {
		if _, _, err := authorizer.RequireItem(ctx, current, query.ParentID); err != nil {
			return nil, 0, err
		}
	}
	if query.LibraryID != "" {
		if _, err := authorizer.RequireLibrary(ctx, current, query.LibraryID); err != nil {
			return nil, 0, err
		}
	}
	return sqlite.SelectCatalog(ctx, s.DB, current, query)
}
