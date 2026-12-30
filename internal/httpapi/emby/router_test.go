package emby

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/auth"
	"kino/internal/scanner"
	"kino/internal/store/sqlite"
	"kino/migrations"
)

func TestClientWorkflow(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := sqlite.Open(":memory:")
	check(err)
	defer store.Close()
	db := store.DB
	check(sqlite.Migrate(ctx, db, migrations.FS))
	root := t.TempDir()
	library, err := sqlite.CreateLibrary(ctx, db, "TV", "series", root)
	check(err)
	movies, err := sqlite.CreateLibrary(ctx, db, "Private", "movies", t.TempDir())
	check(err)
	hash, err := auth.HashPassword("test-only-password")
	check(err)
	user, err := sqlite.CreateUserWithGrants(ctx, db, "viewer", hash, "viewer", []string{library.ID})
	check(err)
	check(os.WriteFile(filepath.Join(root, "pilot.mkv"), []byte("0123456789"), 0600))
	poster, err := os.Create(filepath.Join(root, "poster.png"))
	check(err)
	check(png.Encode(poster, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	check(poster.Close())
	cache := t.TempDir()
	t.Setenv("KINO_POSTER_CACHE", cache)
	for _, id := range []string{library.ID, movies.ID} {
		var data bytes.Buffer
		check(png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 32, 24))))
		check(os.WriteFile(filepath.Join(cache, id+".poster"), data.Bytes(), 0600))
	}
	_, err = sqlite.ReplaceCatalog(ctx, db, library.ID, "scan", []scanner.Discovered{{Kind: "episode", Title: "Pilot", SeriesTitle: "Show", SeasonNumber: 1, EpisodeNumber: 1, RelativePath: "pilot.mkv", ContentType: "video/x-matroska", ArtworkPath: "poster.png", ModifiedAt: time.Now()}})
	check(err)
	mux := http.NewServeMux()
	check(Register(ctx, mux, db))
	token := ""
	request := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" && !strings.Contains(path, "api_key=") {
			req.Header.Set("X-Emby-Authorization", `MediaBrowser Client="SenPlayer", Token="`+token+`"`)
		}
		if strings.Contains(path, "/Videos/") || strings.Contains(path, "/videos/") {
			req.Header.Set("Range", "bytes=2-5")
		}
		result := httptest.NewRecorder()
		mux.ServeHTTP(result, req)
		if result.Code != status {
			t.Fatalf("%s %s: %d want %d", method, req.URL.Path, result.Code, status)
		}
		return result
	}
	for _, prefix := range []string{"", "/emby"} {
		request("GET", prefix+"/System/Info/Public", "", 200)
		request("GET", prefix+"/System/Ext/ServerDomains", "", 401)
	}
	request("GET", "/Items", "", 401)
	request("POST", "/Users/AuthenticateByName", `{"Username":"viewer","Pw":"wrong"}`, 401)
	var login struct{ AccessToken string }
	check(json.Unmarshal(request("POST", "/emby/Users/AuthenticateByName", `{"Username":"viewer","Pw":"test-only-password"}`, 200).Body.Bytes(), &login))
	token = login.AccessToken
	for _, prefix := range []string{"", "/emby"} {
		if request("GET", prefix+"/System/Ext/ServerDomains", "", 200).Body.String() != "[]\n" {
			t.Fatal("server domains")
		}
		var counts map[string]int
		check(json.Unmarshal(request("GET", prefix+"/Items/Counts", "", 200).Body.Bytes(), &counts))
		if counts["EpisodeCount"] != 1 || counts["SeriesCount"] != 1 {
			t.Fatalf("counts=%v", counts)
		}
	}
	request("GET", "/Users/other/Views", "", 403)
	one := func(path, kind string) itemDTO {
		t.Helper()
		var page itemPage
		check(json.Unmarshal(request("GET", path, "", 200).Body.Bytes(), &page))
		if len(page.Items) != 1 || page.Items[0].Type != kind {
			t.Fatalf("unexpected %s page: %+v", kind, page)
		}
		return page.Items[0]
	}
	base := "/Users/" + user.ID
	checkCover := func(path string, width, height int) {
		t.Helper()
		response := request("GET", path, "", 200)
		decoded, format, err := image.Decode(response.Body)
		check(err)
		if response.Header().Get("Content-Type") != "image/"+format || decoded.Bounds().Size() != image.Pt(width, height) {
			t.Fatalf("invalid image %s %v", format, decoded.Bounds())
		}
	}
	request("GET", "/Items/"+movies.ID+"/Images/Primary", "", 404)
	for _, prefix := range []string{"", "/emby"} {
		for _, endpoint := range []string{base + "/Views", base + "/Items", "/Items"} {
			folder := one(prefix+endpoint, "CollectionFolder")
			images := prefix + "/Items/" + folder.ID + "/Images/"
			if folder.ImageTags["Primary"] == "" || len(folder.BackdropImageTags) != 1 || folder.ImagePrimaryUrl != images+"Primary" {
				t.Fatal("missing folder image metadata")
			}
			if !strings.HasPrefix(folder.ImageTags["Primary"], "v8-library-") {
				t.Fatalf("missing cache-busting tag: %s", folder.ImageTags["Primary"])
			}
			checkCover(folder.ImagePrimaryUrl, 32, 24)
			checkCover(images+"Backdrop/0", 32, 24)
		}
	}
	_, err = db.Exec("INSERT INTO user_library_grants(user_id,library_id) VALUES(?,?)", user.ID, movies.ID)
	check(err)
	var folders itemPage
	check(json.Unmarshal(request("GET", base+"/Views", "", 200).Body.Bytes(), &folders))
	if len(folders.Items) != 2 {
		t.Fatalf("expected both authorized libraries: %d", len(folders.Items))
	}
	for _, folder := range folders.Items {
		if folder.CollectionType == "movies" {
			if !strings.HasPrefix(folder.ImageTags["Primary"], "v8-library-") {
				t.Fatal("missing movie library cache tag")
			}
			checkCover(folder.ImagePrimaryUrl, 32, 24)
		}
	}
	var view itemDTO
	for _, folder := range folders.Items {
		if folder.CollectionType == "tvshows" {
			view = folder
		}
	}
	if view.ID == "" {
		t.Fatal("series library not found")
	}
	show := one(base+"/Items?ParentId="+view.ID, "Series")
	var next itemPage
	check(json.Unmarshal(request("GET", "/emby/Shows/NextUp", "", 200).Body.Bytes(), &next))
	var similar itemPage
	check(json.Unmarshal(request("GET", "/emby/Items/"+show.ID+"/Similar", "", 200).Body.Bytes(), &similar))
	season := one("/Shows/"+show.ID+"/Seasons", "Season")
	episode := one("/emby/Shows/"+show.ID+"/Episodes?SeasonId="+season.ID, "Episode")
	if one("/Items?SearchTerm=PiLoT", "Episode").ID != episode.ID {
		t.Fatal("search")
	}
	item := "/Items/" + episode.ID
	checkCover(show.ImagePrimaryUrl, 480, 720)
	var background bytes.Buffer
	check(png.Encode(&background, image.NewRGBA(image.Rect(0, 0, 64, 36))))
	check(os.WriteFile(filepath.Join(cache, show.ID+".backdrop"), background.Bytes(), 0600))
	check(os.WriteFile(filepath.Join(cache, show.ID+".poster"), background.Bytes(), 0600))
	show = one(base+"/Items?ParentId="+view.ID, "Series")
	if len(show.BackdropImageTags) != 1 {
		t.Fatal("missing offline backdrop")
	}
	checkCover(show.ImagePrimaryUrl, 64, 36)
	previousTag := show.ImageTags["Primary"]
	modified := time.Unix(100, 0)
	check(os.Chtimes(filepath.Join(cache, show.ID+".poster"), modified, modified))
	if one(base+"/Items?ParentId="+view.ID, "Series").ImageTags["Primary"] == previousTag {
		t.Fatal("replaced poster retained old tag")
	}
	checkCover("/emby/Items/"+show.ID+"/Images/Backdrop/0", 64, 36)
	_, err = db.Exec("UPDATE media_items SET artwork_path='poster.png' WHERE id=?", season.ID)
	check(err)
	checkCover(episode.ImagePrimaryUrl, 64, 36)
	_, err = db.Exec("UPDATE media_items SET artwork_path=NULL WHERE id=?", season.ID)
	check(err)
	check(os.WriteFile(filepath.Join(cache, show.ID+".backdrop"), []byte("broken"), 0600))
	check(os.Remove(filepath.Join(cache, show.ID+".poster")))
	checkCover("/Items/"+show.ID+"/Images/Backdrop/0", 480, 720)
	checkCover(episode.ImagePrimaryUrl, 2, 2)
	check(os.Truncate(filepath.Join(root, "poster.png"), 33))
	checkCover(episode.ImagePrimaryUrl, 480, 720)
	_, err = db.Exec("UPDATE media_items SET artwork_path=NULL WHERE id=?", episode.ID)
	check(err)
	check(os.WriteFile(filepath.Join(cache, show.ID+".poster"), background.Bytes(), 0600))
	checkCover(episode.ImagePrimaryUrl, 64, 36)
	check(os.WriteFile(filepath.Join(cache, show.ID+".backdrop"), covers["series"], 0600))
	checkCover(item+"/Images/Thumb", 960, 540)
	missing := one("/Shows/"+show.ID+"/Episodes", "Episode")
	if missing.ImageTags["Primary"] == "" || missing.ImagePrimaryUrl == "" {
		t.Fatal("missing inherited artwork metadata")
	}
	// Publication replaces the entire directory, even when image timestamps and sizes are preserved.
	show = one(base+"/Items?ParentId="+view.ID, "Series")
	oldBackdrop := request("GET", item+"/Images/Thumb", "", 200).Header().Get("ETag")
	syncDir := t.TempDir()
	t.Setenv("KINO_SYNC_DIR", syncDir)
	const version = "v-0123456789abcdef0123456789abcdef"
	published := filepath.Join(syncDir, version)
	check(os.Mkdir(published, 0700))
	for _, name := range []string{library.ID + ".poster", movies.ID + ".poster", show.ID + ".poster", show.ID + ".backdrop"} {
		original := filepath.Join(cache, name)
		data, err := os.ReadFile(original)
		check(err)
		info, err := os.Stat(original)
		check(err)
		copyPath := filepath.Join(published, name)
		check(os.WriteFile(copyPath, data, 0600))
		check(os.Chtimes(copyPath, info.ModTime(), info.ModTime()))
	}
	check(os.WriteFile(filepath.Join(syncDir, "status.json"), []byte(`{"state":"success","version":"`+version+`"}`), 0600))
	cache = published
	updated := one(base+"/Items?ParentId="+view.ID, "Series")
	if updated.ImageTags["Primary"] == show.ImageTags["Primary"] || updated.BackdropImageTags[0] == show.BackdropImageTags[0] {
		t.Fatal("publication retained old series image tags")
	}
	if one("/Shows/"+show.ID+"/Episodes", "Episode").ImageTags["Thumb"] == missing.ImageTags["Thumb"] || request("GET", item+"/Images/Thumb", "", 200).Header().Get("ETag") == oldBackdrop {
		t.Fatal("publication retained old inherited episode artwork")
	}
	var updatedFolders itemPage
	check(json.Unmarshal(request("GET", base+"/Views", "", 200).Body.Bytes(), &updatedFolders))
	for _, folder := range updatedFolders.Items {
		if folder.ID == view.ID && folder.ImageTags["Primary"] == view.ImageTags["Primary"] {
			t.Fatal("publication retained old library image tag")
		}
	}
	check(os.WriteFile(filepath.Join(cache, episode.ID+".poster"), background.Bytes(), 0600))
	if one("/Shows/"+show.ID+"/Episodes", "Episode").ImageTags["Primary"] == missing.ImageTags["Primary"] {
		t.Fatal("episode still did not refresh tag")
	}
	checkCover(episode.ImagePrimaryUrl, 64, 36)
	_, err = sqlite.ReplaceCatalog(ctx, db, movies.ID, "scan2", []scanner.Discovered{{Kind: "movie", Title: "Missing poster", RelativePath: "missing.mp4", ModifiedAt: time.Now()}})
	check(err)
	for _, prefix := range []string{"", "/emby"} {
		movie := one(prefix+"/Items?ParentId="+movies.ID, "Movie")
		if movie.ImageTags["Primary"] == "" || movie.ImagePrimaryUrl != prefix+"/Items/"+movie.ID+"/Images/Primary" {
			t.Fatal("missing movie image metadata")
		}
		checkCover(movie.ImagePrimaryUrl, 480, 720)
		checkCover(prefix+"/Items/"+movies.ID+"/Images/Primary/0", 32, 24)
	}
	if !strings.Contains(request("GET", "/emby/Search/Hints?SearchTerm=Pilot", "", 200).Body.String(), episode.ID) {
		t.Fatal("missing search hint")
	}
	request("GET", base+item, "", 200)
	if request("GET", item+"/Images/Primary?api_key="+token, "", 200).Header().Get("Content-Type") != "image/png" {
		t.Fatal("poster")
	}
	var info struct {
		MediaSources []struct{ Container, DirectStreamUrl, Path string }
	}
	path := "/Videos/" + episode.ID + "/stream.mkv?Static=true"
	for _, prefix := range []string{"", "/emby"} {
		check(json.Unmarshal(request("POST", prefix+item+"/PlaybackInfo", "{}", 200).Body.Bytes(), &info))
		if len(info.MediaSources) != 1 || info.MediaSources[0].Container != "mkv" || info.MediaSources[0].DirectStreamUrl != path || info.MediaSources[0].Path != path {
			t.Fatal("source")
		}
	}
	var streamPaths []string
	for _, prefix := range []string{"", "/emby", "/emby/emby"} {
		for _, route := range []string{"/Videos/", "/videos/"} {
			streamPath := prefix + route + episode.ID + "/stream.mkv"
			streamPaths = append(streamPaths, streamPath)
			result := request("GET", streamPath, "", 206)
			if result.Body.String() != "2345" || result.Header().Get("Content-Range") != "bytes 2-5/10" {
				t.Fatalf("invalid range for %s%s", prefix, route)
			}
			request("GET", prefix+route+"invalid-id/stream.mkv", "", 404)
			request("GET", prefix+route+episode.ID+"/unknown.mkv", "", 404)
		}
	}
	request("GET", "/emby"+path, "", 206)
	request("GET", "/emby/videos/"+episode.ID+"/original.mkv", "", 206)
	start := `{"ItemId":"` + episode.ID + `"`
	request("POST", "/Sessions/Playing", start+`}`, 204)
	request("POST", "/Sessions/Playing/Progress", start+`,"PositionTicks":120000000,"RunTimeTicks":900000000}`, 204)
	request("POST", "/Sessions/Playing/Stopped", start+`,"PositionTicks":140000000}`, 204)
	request("POST", "/Sessions/Playing", start+`,"PositionTicks":0}`, 204)
	resumed := one(base+"/Items/Resume", "Episode")
	if resumed.UserData.PlaybackPositionTicks != 140000000 || resumed.RunTimeTicks != 900000000 {
		t.Fatal("resume")
	}
	_, err = db.Exec("DELETE FROM user_library_grants WHERE user_id=?", user.ID)
	check(err)
	for _, streamPath := range streamPaths {
		request("GET", streamPath, "", 404)
	}
	request("GET", view.ImagePrimaryUrl, "", 404)
	request("GET", item+"/Images/Primary", "", 404)
	request("POST", "/Sessions/Playing/Progress", start+`,"PositionTicks":150000000}`, 404)
	request("POST", "/Sessions/Logout", "", 204)
	request("GET", "/Users/Me", "", 401)
	token = ""
	for _, streamPath := range streamPaths {
		request("GET", streamPath, "", 401)
	}
}
