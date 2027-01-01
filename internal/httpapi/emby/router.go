package emby

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"kino/internal/app"
	"kino/internal/store/sqlite"
	"kino/internal/transcode"
)

type API struct {
	sessions   app.EmbySessions
	catalog    app.CatalogService
	playback   app.PlaybackService
	progress   app.ProgressService
	transcoder *transcode.Manager
	serverID   string
	prefix     string
}

func Register(ctx context.Context, mux *http.ServeMux, db *sql.DB) error {
	return RegisterWithTranscoder(ctx, mux, db, nil)
}

func RegisterWithTranscoder(ctx context.Context, mux *http.ServeMux, db *sql.DB, transcoder *transcode.Manager) error {
	a := API{
		sessions:   app.EmbySessions{DB: db},
		catalog:    app.CatalogService{DB: db},
		playback:   app.PlaybackService{DB: db},
		progress:   app.ProgressService{DB: db},
		transcoder: transcoder,
	}
	id, err := a.sessions.ServerID(ctx)
	if err != nil {
		return err
	}
	a.serverID = id
	for _, prefix := range []string{"", "/emby"} {
		a.prefix = prefix
		add := func(method, path string, f http.HandlerFunc) {
			mux.HandleFunc(method+" "+prefix+path, f)
		}
		get := func(path string, f userHandler) { add("GET", path, a.requireUser(f)) }
		post := func(path string, f userHandler) { add("POST", path, a.requireUser(f)) }

		add("GET", "/System/Info/Public", a.publicInfo)
		add("GET", "/system/info/public", a.publicInfo)
		add("GET", "/System/Info/Public/{$}", a.publicInfo)
		get("/System/Ext/ServerDomains", a.serverDomains)
		add("GET", "/Users/Public", func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []any{}) })
		add("POST", "/Users/AuthenticateByName", a.login)
		add("GET", "/Users", a.requireRefreshKey(a.refreshUsers))
		add("GET", "/Users/Query", a.requireRefreshKey(a.refreshUsers))
		add("GET", "/Library/VirtualFolders/Query", a.requireRefreshKey(a.refreshVirtualFolders))
		add("GET", "/Library/SelectableMediaFolders", a.requireRefreshKey(a.refreshFolders))
		add("POST", "/Library/Refresh", a.requireRefreshKey(a.refreshLibrary))
		add("POST", "/Items/{itemID}/Refresh", a.requireRefreshKey(a.refreshLibrary))
		add("GET", "/System/Info", a.refreshOrUser(a.refreshInfo, func(w http.ResponseWriter, r *http.Request, _ sqlite.User) { a.publicInfo(w, r) }))
		get("/Users/Me", a.currentUser)
		get("/Users/{userID}", a.currentUser)
		add("GET", "/Users/{userID}/Views", a.refreshOrUser(a.refreshViews, a.views))
		get("/UserViews", a.views)
		get("/Users/{userID}/Items/Root", a.rootItem)
		add("GET", "/Users/{userID}/Items", a.refreshOrUser(a.refreshItems, a.items))
		add("GET", "/Items", a.refreshOrUser(a.refreshItems, a.items))
		add("GET", "/Items/Counts", a.refreshOrUser(a.refreshCounts, a.counts))
		get("/Search/Hints", a.searchHints)
		get("/Users/{userID}/Items/{itemID}", a.item)
		get("/Items/{itemID}", a.item)
		get("/Users/{userID}/Items/Latest", a.latest)
		get("/Items/Latest", a.latest)
		get("/Users/{userID}/Items/Resume", a.resume)
		get("/Items/Resume", a.resume)
		get("/Shows/{itemID}/Seasons", a.seasons)
		get("/Shows/{itemID}/Episodes", a.episodes)
		get("/Shows/NextUp", a.nextUp)
		get("/Items/{itemID}/Images/{imageType}", a.artwork)
		get("/Items/{itemID}/Images/{imageType}/0", a.artwork)
		get("/Items/{itemID}/Similar", a.similar)
		get("/Items/{itemID}/PlaybackInfo", a.playbackInfo)
		post("/Items/{itemID}/PlaybackInfo", a.playbackInfo)
		for _, path := range []string{"/Videos/{itemID}/{file}", "/videos/{itemID}/{file}"} {
			get(path, a.stream)
			if prefix == "/emby" {
				get("/emby"+path, a.stream)
			}
		}
		if prefix == "/emby" {
			if a.transcoder != nil {
				get("/api/v1/playback/{sessionID}/{resource...}", a.playbackResource)
				get("/emby/api/v1/playback/{sessionID}/{resource...}", a.playbackResource)
			}
		}
		post("/Sessions/Playing", a.playing)
		post("/Sessions/Playing/Progress", a.saveProgress)
		post("/Sessions/Playing/Stopped", a.saveProgress)
		post("/Sessions/Logout", a.logout)
	}
	return nil
}

type userHandler func(http.ResponseWriter, *http.Request, sqlite.User)

func (a API) requireUser(f userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		user, err := a.sessions.User(r.Context(), accessToken(r))
		if err != nil {
			respondError(w, err)
			return
		}
		for _, id := range []string{r.PathValue("userID"), parameter(r.URL.Query(), "UserId")} {
			if id != "" && id != user.ID {
				http.Error(w, "user does not match access token", http.StatusForbidden)
				return
			}
		}
		f(w, r, user)
	}
}

func accessToken(r *http.Request) string {
	return app.EmbyAccessToken(r)
}

func parameter(query url.Values, key string) string {
	if query.Has(key) {
		return query.Get(key)
	}
	for name, values := range query {
		if strings.EqualFold(name, key) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

func jsonResponse(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	_ = json.NewEncoder(w).Encode(value)
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid JSON request", http.StatusBadRequest)
		return false
	}
	return true
}

func respondError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, app.ErrUnauthorized):
		status = http.StatusUnauthorized
	case errors.Is(err, sqlite.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, app.ErrInvalidProgress):
		status = http.StatusBadRequest
	}
	http.Error(w, http.StatusText(status), status)
}

func (a API) publicInfo(w http.ResponseWriter, _ *http.Request) {
	jsonResponse(w, map[string]any{
		"Id": a.serverID, "ServerName": "Kino", "ProductName": "Kino",
		"Version": "4.8.0.0", "StartupWizardCompleted": true,
	})
}

func (a API) userInfo(user sqlite.User) map[string]any {
	return map[string]any{
		"Id": user.ID, "Name": user.Name, "ServerId": a.serverID, "HasPassword": true,
		"Policy":        map[string]bool{"IsAdministrator": user.Role == "administrator", "EnableMediaPlayback": true},
		"Configuration": map[string]any{},
	}
}

func (a API) currentUser(w http.ResponseWriter, _ *http.Request, user sqlite.User) {
	jsonResponse(w, a.userInfo(user))
}

func (a API) login(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(accessToken(r), sqlite.RefreshTokenPrefix) {
		respondError(w, app.ErrUnauthorized)
		return
	}
	var body struct {
		Username string
		Pw       string
	}
	if !readJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Username) == "" || body.Pw == "" || len(body.Pw) > 4096 {
		respondError(w, app.ErrUnauthorized)
		return
	}
	user, token, err := a.sessions.Login(r.Context(), body.Username, body.Pw)
	if err != nil {
		respondError(w, err)
		return
	}
	jsonResponse(w, map[string]any{
		"User": a.userInfo(user), "AccessToken": token, "ServerId": a.serverID,
		"SessionInfo": map[string]any{"UserId": user.ID, "UserName": user.Name, "ServerId": a.serverID},
	})
}

func (a API) logout(w http.ResponseWriter, r *http.Request, _ sqlite.User) {
	if err := a.sessions.Logout(r.Context(), accessToken(r)); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
