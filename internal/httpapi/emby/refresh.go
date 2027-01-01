package emby

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"kino/internal/app"
	"kino/internal/store/sqlite"
)

const moviePilotUserID = "kino-moviepilot"

type refreshHandler func(http.ResponseWriter, *http.Request, sqlite.RefreshKey)

func (a API) refreshOrUser(refresh refreshHandler, user userHandler) http.HandlerFunc {
	regular := a.requireUser(user)
	limited := a.requireRefreshKey(refresh)
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(accessToken(r), sqlite.RefreshTokenPrefix) {
			limited(w, r)
			return
		}
		regular(w, r)
	}
}

func (a API) requireRefreshKey(handler refreshHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		key, err := sqlite.LookupRefreshKey(r.Context(), a.sessions.DB, accessToken(r))
		if errors.Is(err, sqlite.ErrNotFound) {
			respondError(w, app.ErrUnauthorized)
			return
		}
		if err != nil {
			respondError(w, err)
			return
		}
		for _, id := range []string{r.PathValue("userID"), parameter(r.URL.Query(), "UserId")} {
			if id != "" && id != moviePilotUserID {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		handler(w, r, key)
	}
}

func (a API) refreshUsers(w http.ResponseWriter, r *http.Request, _ sqlite.RefreshKey) {
	users := []map[string]any{{
		"Id": moviePilotUserID, "Name": "MoviePilot", "ServerId": a.serverID,
		"Policy": map[string]bool{"IsAdministrator": false, "EnableMediaPlayback": false},
	}}
	if strings.HasSuffix(r.URL.Path, "/Query") {
		jsonResponse(w, map[string]any{"Items": users, "TotalRecordCount": len(users)})
		return
	}
	jsonResponse(w, users)
}

func (a API) refreshVirtualFolders(w http.ResponseWriter, _ *http.Request, key sqlite.RefreshKey) {
	folders := make([]map[string]any, 0, len(key.Libraries))
	for _, library := range key.Libraries {
		folders = append(folders, map[string]any{
			"ItemId": library.ID, "Name": library.Name,
			"LibraryOptions": map[string]any{"PathInfos": []map[string]string{{"Path": library.Path}}},
		})
	}
	jsonResponse(w, map[string]any{"Items": folders, "TotalRecordCount": len(folders)})
}

func (a API) refreshCounts(w http.ResponseWriter, r *http.Request, key sqlite.RefreshKey) {
	var movies, series, episodes int
	err := a.sessions.DB.QueryRowContext(r.Context(), `SELECT count(*) FILTER (WHERE m.kind='movie'),
		count(*) FILTER (WHERE m.kind='series'), count(*) FILTER (WHERE m.kind='episode')
		FROM media_items m JOIN refresh_key_libraries g ON g.library_id=m.library_id
		JOIN libraries l ON l.id=m.library_id AND l.enabled=1 WHERE g.key_id=?`, key.ID).Scan(&movies, &series, &episodes)
	if err != nil {
		respondError(w, err)
		return
	}
	jsonResponse(w, map[string]int{"MovieCount": movies, "SeriesCount": series, "EpisodeCount": episodes})
}

func (a API) refreshInfo(w http.ResponseWriter, r *http.Request, _ sqlite.RefreshKey) {
	a.publicInfo(w, r)
}

func (a API) refreshFolders(w http.ResponseWriter, _ *http.Request, key sqlite.RefreshKey) {
	folders := make([]map[string]any, 0, len(key.Libraries))
	for _, library := range key.Libraries {
		folders = append(folders, map[string]any{
			"Id": library.ID, "Name": library.Name,
			"SubFolders": []map[string]string{{"Path": library.Path}},
		})
	}
	jsonResponse(w, folders)
}

func (a API) refreshViews(w http.ResponseWriter, _ *http.Request, key sqlite.RefreshKey) {
	page := itemPage{Items: make([]itemDTO, 0, len(key.Libraries)), TotalRecordCount: len(key.Libraries)}
	for _, library := range key.Libraries {
		collection := "movies"
		if library.Type == "series" {
			collection = "tvshows"
		}
		page.Items = append(page.Items, itemDTO{ID: library.ID, Name: library.Name, ServerID: a.serverID,
			Type: "CollectionFolder", IsFolder: true, CollectionType: collection})
	}
	jsonResponse(w, page)
}

func (a API) refreshItems(w http.ResponseWriter, r *http.Request, key sqlite.RefreshKey) {
	query := r.URL.Query()
	parent := parameter(query, "ParentId")
	if parent != "" && !key.AllowsLibrary(parent) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	limit, start := 100, 0
	for name, value := range map[string]*int{"Limit": &limit, "StartIndex": &start} {
		if raw := parameter(query, name); raw != "" {
			n, err := strconv.ParseUint(raw, 10, 31)
			if err != nil {
				http.Error(w, "invalid pagination", http.StatusBadRequest)
				return
			}
			*value = int(n)
		}
	}
	limit = min(limit, 100)
	types := parameter(query, "IncludeItemTypes")
	movies, series := types == "", types == ""
	for _, kind := range strings.Split(types, ",") {
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "movie":
			movies = true
		case "series":
			series = true
		}
	}
	items, total, err := sqlite.SearchRefreshItems(r.Context(), a.sessions.DB, key.ID, parent,
		strings.TrimSpace(parameter(query, "SearchTerm")), movies, series, start, limit)
	if err != nil {
		respondError(w, err)
		return
	}
	page := itemPage{Items: make([]itemDTO, 0, len(items)), TotalRecordCount: total, StartIndex: start}
	for _, item := range items {
		page.Items = append(page.Items, itemDTO{ID: item.ID, Name: item.Title, Type: embyKinds[item.Kind],
			ServerID: a.serverID, ParentID: item.LibraryID, ProductionYear: item.Year, IsFolder: item.Kind == "series"})
	}
	jsonResponse(w, page)
}

func (a API) refreshLibrary(w http.ResponseWriter, r *http.Request, key sqlite.RefreshKey) {
	ids := make([]string, 0, len(key.Libraries))
	if target := r.PathValue("itemID"); target != "" {
		libraryID, err := sqlite.RefreshTargetLibrary(r.Context(), a.sessions.DB, key.ID, target)
		if errors.Is(err, sqlite.ErrNotFound) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err != nil {
			respondError(w, err)
			return
		}
		ids = append(ids, libraryID)
	} else {
		for _, library := range key.Libraries {
			ids = append(ids, library.ID)
		}
	}
	if err := app.QueueRefreshForKey(r.Context(), a.sessions.DB, key.ID, ids); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
