package emby

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kino/internal/store/sqlite"
	"kino/migrations"
)

func TestMoviePilotRefreshRoutes(t *testing.T) {
	ctx := t.Context()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db := store.DB
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(sqlite.Migrate(ctx, db, migrations.FS))
	create := func(name, kind string) string {
		library, err := sqlite.CreateLibrary(ctx, db, name, kind, t.TempDir())
		check(err)
		return library.ID
	}
	movies, series, private := create("Movies", "movies"), create("TV", "series"), create("Private", "movies")
	_, err = db.Exec(`INSERT INTO users(id,name,password_hash,role,created_at,updated_at) VALUES('real','Real Admin','unused','administrator','','')`)
	check(err)
	_, err = db.Exec(`INSERT INTO media_items(id,library_id,kind,title,sort_title,year,overview,metadata_source,created_at,updated_at) VALUES
		('film',?,'movie','Film','Film',2021,'sensitive','filename','',''),
		('show',?,'series','Show','Show',2022,'sensitive','filename','',''),
		('episode',?,'episode','Pilot','Pilot',2022,'sensitive','filename','',''),
		('hidden',?,'movie','Film','Film',2020,'sensitive','filename','','')`, movies, series, series, private)
	check(err)
	key, token, err := sqlite.CreateRefreshKey(ctx, db, "mp", []sqlite.RefreshLibrary{{ID: movies, Path: "/media/movie"}, {ID: series, Path: "/media/tvshow"}})
	check(err)
	mux := http.NewServeMux()
	check(Register(ctx, mux, db))
	request := func(method, path string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(`{"Username":"Real Admin","Pw":"pw"}`))
		if !strings.Contains(path, "api_key=") {
			req.Header.Set("X-Emby-Token", token)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: %d, expected %d", method, req.URL.Path, res.Code, status)
		}
		body := res.Body.String()
		for _, secret := range []string{private, "Real Admin", "sensitive", "hidden", token} {
			if strings.Contains(body, secret) {
				t.Fatalf("%s leaked private data", req.URL.Path)
			}
		}
		return body
	}
	var users []struct {
		ID, Name string
		Policy   map[string]bool
	}
	check(json.Unmarshal([]byte(request("GET", "/Users?api_key="+token, 200)), &users))
	if len(users) != 1 || users[0].Name != "MoviePilot" || users[0].ID == "real" || users[0].Policy["IsAdministrator"] || users[0].Policy["EnableMediaPlayback"] {
		t.Fatal(users)
	}
	base := "/emby/Users/" + users[0].ID
	for path, expected := range map[string]string{
		"/System/Info":                         `"Id":`,
		"/emby/Users/Query":                    `"TotalRecordCount":1`,
		"/emby/Items/Counts":                   `"MovieCount":1`,
		"/emby/Library/SelectableMediaFolders": `"SubFolders":[{"Path":"/media/movie"}]`,
		"/emby/Library/VirtualFolders/Query":   `"PathInfos":[{"Path":"/media/tvshow"}]`,
		base + "/Views":                        `"CollectionType":"tvshows"`,
	} {
		if body := request("GET", path, 200); !strings.Contains(body, expected) {
			t.Fatal(path, body)
		}
	}
	for _, query := range []struct {
		path, id string
		year     int
	}{
		{"/emby/Items?IncludeItemTypes=Movie&SearchTerm=Film&Recursive=true&Limit=10&api_key=" + token, "film", 2021},
		{base + "/Items?IncludeItemTypes=Series&SearchTerm=Show&Limit=10", "show", 2022},
	} {
		var page itemPage
		check(json.Unmarshal([]byte(request("GET", query.path, 200)), &page))
		if page.TotalRecordCount != 1 || len(page.Items) != 1 || page.Items[0].ID != query.id || page.Items[0].ProductionYear == nil || *page.Items[0].ProductionYear != query.year {
			t.Fatal(page)
		}
	}
	var count itemPage
	check(json.Unmarshal([]byte(request("GET", base+"/Items?ParentId="+series+"&IncludeItemTypes=Movie,Series&Limit=0", 200)), &count))
	if count.TotalRecordCount != 1 || count.Items == nil || len(count.Items) != 0 {
		t.Fatal(count)
	}
	request("GET", "/emby/Users/real/Views", 403)
	request("GET", base+"/Items?ParentId="+private, 403)
	request("GET", "/emby/Items?UserId=real", 403)
	request("POST", "/emby/Users/AuthenticateByName", 401)
	for _, path := range []string{"/emby/Users/Me", "/emby/Items/film", "/emby/Videos/film/stream", base + "/Items/Latest"} {
		request("GET", path, 401)
	}
	for _, target := range []string{private, "hidden", "unknown"} {
		request("POST", "/emby/Items/"+target+"/Refresh", 403)
	}
	for _, target := range []string{movies, "show", "episode"} {
		request("POST", "/emby/Items/"+target+"/Refresh?Recursive=true&api_key="+token, 204)
	}
	request("POST", "/emby/Library/Refresh", 204)
	var queued int
	check(db.QueryRow(`SELECT count(*) FROM refresh_queue WHERE library_id IN (?,?)`, movies, series).Scan(&queued))
	if queued != 2 {
		t.Fatal(queued)
	}
	check(db.QueryRow(`SELECT count(*) FROM refresh_queue`).Scan(&queued))
	if queued != 2 {
		t.Fatal(queued)
	}
	check(sqlite.DeleteRefreshKey(ctx, db, key.ID))
	request("GET", "/Users", 401)
	request("POST", "/emby/Library/Refresh", 401)
	check(db.QueryRow(`SELECT count(*) FROM refresh_queue`).Scan(&queued))
	if queued != 0 {
		t.Fatal(queued)
	}
}
