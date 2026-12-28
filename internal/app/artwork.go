package app

import (
	"context"
	"kino/internal/media"
	"kino/internal/store/sqlite"
	"os"
)

func (s CatalogService) Artwork(ctx context.Context, user sqlite.User, id string) (*os.File, string, string, error) {
	item, err := s.Detail(ctx, user, id)
	if err != nil {
		return nil, "", "", err
	}
	library, err := s.Library(ctx, user, item.LibraryID)
	if err != nil {
		return nil, "", "", err
	}
	if root, name, ok := media.CachedPoster(item.Kind, id); ok {
		file, kind, etag, err := media.OpenArtwork(root, name)
		if err == nil {
			return file, kind, etag, nil
		}
	}
	path, err := sqlite.GetArtworkPath(ctx, s.DB, id)
	if err != nil {
		return nil, "", "", err
	}
	if path != "" {
		file, kind, etag, err := media.OpenArtwork(library.RootPath, path)
		if err == nil {
			return file, kind, etag, nil
		}
	}
	return nil, "", "", sqlite.ErrNotFound
}
