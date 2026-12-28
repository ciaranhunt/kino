package app_test

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kino/internal/app"
	"kino/internal/scanner"
	"kino/internal/store/sqlite"
	"kino/migrations"
)

type authFixture struct {
	store       *sqlite.Store
	admin       sqlite.User
	alice       sqlite.User
	bob         sqlite.User
	aliceLib    sqlite.Library
	bobLib      sqlite.Library
	aliceItemID string
	bobItemID   string
}

func newAuthFixture(t *testing.T) authFixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := sqlite.Migrate(ctx, store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	admin, err := sqlite.CreateFirstAdministrator(ctx, store.DB, "admin", "unused-hash")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := sqlite.CreateUser(ctx, store.DB, "alice", "unused-hash", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := sqlite.CreateUser(ctx, store.DB, "bob", "unused-hash", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	aliceLib, aliceItemID := seedAuthorizedLibrary(t, store, "Alice Movies")
	bobLib, bobItemID := seedAuthorizedLibrary(t, store, "Bob Movies")
	for _, grant := range []struct {
		userID, libraryID string
	}{{alice.ID, aliceLib.ID}, {bob.ID, bobLib.ID}} {
		if _, err := store.DB.Exec("INSERT INTO user_library_grants(user_id,library_id) VALUES(?,?)", grant.userID, grant.libraryID); err != nil {
			t.Fatal(err)
		}
	}
	return authFixture{store: store, admin: admin, alice: alice, bob: bob, aliceLib: aliceLib, bobLib: bobLib, aliceItemID: aliceItemID, bobItemID: bobItemID}
}

func seedAuthorizedLibrary(t *testing.T, store *sqlite.Store, name string) (sqlite.Library, string) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	library, err := sqlite.CreateLibrary(ctx, store.DB, name, "movies", root)
	if err != nil {
		t.Fatal(err)
	}
	media := []byte("0123456789")
	if err := os.WriteFile(filepath.Join(root, "film.mp4"), media, 0600); err != nil {
		t.Fatal(err)
	}
	poster, err := os.Create(filepath.Join(root, "poster.png"))
	if err != nil {
		t.Fatal(err)
	}
	imageData := image.NewRGBA(image.Rect(0, 0, 2, 2))
	imageData.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(poster, imageData); err != nil {
		_ = poster.Close()
		t.Fatal(err)
	}
	if err := poster.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ReplaceCatalog(ctx, store.DB, library.ID, "scan-"+library.ID, []scanner.Discovered{{
		Kind: "movie", Title: name, RelativePath: "film.mp4", ArtworkPath: "poster.png", ContentType: "video/mp4", ModifiedAt: time.Now(),
	}}); err != nil {
		t.Fatal(err)
	}
	var itemID string
	if err := store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND kind='movie'", library.ID).Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	return library, itemID
}

func TestAuthorizationMatrixForCatalogPlaybackAndProgress(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	catalog := app.CatalogService{DB: f.store.DB}
	playback := app.PlaybackService{DB: f.store.DB}
	progress := app.ProgressService{DB: f.store.DB}

	checkUser := func(user sqlite.User, ownLib sqlite.Library, ownItem, otherLib, otherItem string, offset int64) {
		t.Helper()
		libraries, err := catalog.ListLibraries(ctx, user)
		if err != nil || len(libraries) != 1 || libraries[0].ID != ownLib.ID {
			t.Fatalf("%s libraries=%+v err=%v", user.Name, libraries, err)
		}
		if page, err := catalog.List(ctx, user, sqlite.CatalogQuery{LibraryID: ownLib.ID, Limit: 50}); err != nil || len(page.Items) != 1 || page.Items[0].ID != ownItem {
			t.Fatalf("%s own list=%+v err=%v", user.Name, page, err)
		}
		if page, err := catalog.Search(ctx, user, ownLib.ID, "movies", "", 50); err != nil || len(page.Items) != 1 || page.Items[0].ID != ownItem {
			t.Fatalf("%s own search=%+v err=%v", user.Name, page, err)
		}
		if item, err := catalog.Detail(ctx, user, ownItem); err != nil || item.ID != ownItem {
			t.Fatalf("%s own detail=%+v err=%v", user.Name, item, err)
		}
		artwork, _, _, err := catalog.Artwork(ctx, user, ownItem)
		if err != nil {
			t.Fatalf("%s own artwork=%v", user.Name, err)
		}
		_ = artwork.Close()
		stream, err := playback.Stream(ctx, user, ownItem)
		if err != nil {
			t.Fatalf("%s own stream=%v", user.Name, err)
		}
		_ = stream.File.Close()
		if _, err := progress.Save(ctx, user, ownItem, app.ProgressUpdate{PositionMs: offset, DurationMs: 10000}); err != nil {
			t.Fatalf("%s own save=%v", user.Name, err)
		}
		if saved, err := progress.Get(ctx, user, ownItem); err != nil || saved.PositionMs != offset {
			t.Fatalf("%s own progress=%+v err=%v", user.Name, saved, err)
		}

		if _, err := catalog.List(ctx, user, sqlite.CatalogQuery{LibraryID: otherLib, Limit: 50}); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatalf("%s other list=%v", user.Name, err)
		}
		if _, err := catalog.Search(ctx, user, otherLib, "movies", "", 50); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatalf("%s other search=%v", user.Name, err)
		}
		if _, err := catalog.Detail(ctx, user, otherItem); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatalf("%s other detail=%v", user.Name, err)
		}
		if file, _, _, err := catalog.Artwork(ctx, user, otherItem); file != nil || !errors.Is(err, sqlite.ErrNotFound) {
			if file != nil {
				_ = file.Close()
			}
			t.Fatalf("%s other artwork=%v", user.Name, err)
		}
		if stream, err := playback.Stream(ctx, user, otherItem); stream != nil || !errors.Is(err, sqlite.ErrNotFound) {
			if stream != nil {
				_ = stream.File.Close()
			}
			t.Fatalf("%s other stream=%v", user.Name, err)
		}
		if _, err := progress.Get(ctx, user, otherItem); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatalf("%s other progress=%v", user.Name, err)
		}
		if _, err := progress.Save(ctx, user, otherItem, app.ProgressUpdate{}); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatalf("%s other save=%v", user.Name, err)
		}
		if _, err := catalog.Files(ctx, user, ownItem); !errors.Is(err, app.ErrAdministratorRequired) {
			t.Fatalf("%s viewer files=%v", user.Name, err)
		}
	}

	checkUser(f.alice, f.aliceLib, f.aliceItemID, f.bobLib.ID, f.bobItemID, 1000)
	checkUser(f.bob, f.bobLib, f.bobItemID, f.aliceLib.ID, f.aliceItemID, 2000)

	disabledUser := f.alice
	if _, err := f.store.DB.Exec("UPDATE users SET enabled=0 WHERE id=?", disabledUser.ID); err != nil {
		t.Fatal(err)
	}
	disabledOperations := map[string]func() error{
		"list libraries": func() error { _, err := catalog.ListLibraries(ctx, disabledUser); return err },
		"list catalog": func() error {
			_, err := catalog.List(ctx, disabledUser, sqlite.CatalogQuery{LibraryID: f.aliceLib.ID})
			return err
		},
		"search": func() error { _, err := catalog.Search(ctx, disabledUser, f.aliceLib.ID, "movies", "", 50); return err },
		"detail": func() error { _, err := catalog.Detail(ctx, disabledUser, f.aliceItemID); return err },
		"artwork": func() error {
			file, _, _, err := catalog.Artwork(ctx, disabledUser, f.aliceItemID)
			if file != nil {
				_ = file.Close()
			}
			return err
		},
		"stream": func() error {
			stream, err := playback.Stream(ctx, disabledUser, f.aliceItemID)
			if stream != nil {
				_ = stream.File.Close()
			}
			return err
		},
		"progress get": func() error { _, err := progress.Get(ctx, disabledUser, f.aliceItemID); return err },
		"progress save": func() error {
			_, err := progress.Save(ctx, disabledUser, f.aliceItemID, app.ProgressUpdate{})
			return err
		},
		"files": func() error { _, err := catalog.Files(ctx, disabledUser, f.aliceItemID); return err },
	}
	for name, operation := range disabledOperations {
		if err := operation(); !errors.Is(err, app.ErrUnauthorized) {
			t.Fatalf("disabled user %s=%v", name, err)
		}
	}

	if _, err := f.store.DB.Exec("DELETE FROM user_library_grants WHERE user_id=?", f.bob.ID); err != nil {
		t.Fatal(err)
	}
	libraries, err := catalog.ListLibraries(ctx, f.bob)
	if err != nil || len(libraries) != 0 {
		t.Fatalf("revoked libraries=%+v err=%v", libraries, err)
	}
	revokedOperations := map[string]func() error{
		"list": func() error {
			_, err := catalog.List(ctx, f.bob, sqlite.CatalogQuery{LibraryID: f.bobLib.ID})
			return err
		},
		"search": func() error { _, err := catalog.Search(ctx, f.bob, f.bobLib.ID, "movies", "", 50); return err },
		"detail": func() error { _, err := catalog.Detail(ctx, f.bob, f.bobItemID); return err },
		"artwork": func() error {
			file, _, _, err := catalog.Artwork(ctx, f.bob, f.bobItemID)
			if file != nil {
				_ = file.Close()
			}
			return err
		},
		"stream": func() error {
			stream, err := playback.Stream(ctx, f.bob, f.bobItemID)
			if stream != nil {
				_ = stream.File.Close()
			}
			return err
		},
		"progress get": func() error { _, err := progress.Get(ctx, f.bob, f.bobItemID); return err },
		"progress save": func() error {
			_, err := progress.Save(ctx, f.bob, f.bobItemID, app.ProgressUpdate{})
			return err
		},
	}
	for name, operation := range revokedOperations {
		if err := operation(); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatalf("revoked user %s=%v", name, err)
		}
	}
	if _, err := catalog.Files(ctx, f.admin, f.aliceItemID); err != nil {
		t.Fatalf("administrator file listing=%v", err)
	}
}
