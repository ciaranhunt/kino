package emby

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"kino/internal/media"
	"kino/internal/store/sqlite"
)

const rootID = "kino-root"

var embyKinds = map[string]string{"movie": "Movie", "series": "Series", "season": "Season", "episode": "Episode"}

type itemDTO struct {
	ID                string `json:"Id"`
	ServerID          string `json:"ServerId"`
	Name              string
	Type              string
	IsFolder          bool
	CollectionType    string            `json:",omitempty"`
	MediaType         string            `json:",omitempty"`
	ParentID          string            `json:"ParentId,omitempty"`
	Overview          *string           `json:",omitempty"`
	ProductionYear    *int              `json:",omitempty"`
	IndexNumber       *int              `json:",omitempty"`
	ParentIndexNumber *int              `json:",omitempty"`
	SeriesID          string            `json:"SeriesId,omitempty"`
	SeriesName        string            `json:",omitempty"`
	SeasonID          string            `json:"SeasonId,omitempty"`
	ImageTags         map[string]string `json:",omitempty"`
	BackdropImageTags []string          `json:",omitempty"`
	ImagePrimaryUrl   string            `json:",omitempty"`
	ChildCount        int               `json:",omitempty"`
	RunTimeTicks      int64             `json:",omitempty"`
	UserData          *userData         `json:",omitempty"`
}

type userData struct {
	PlaybackPositionTicks int64
	Played                bool
	PlayCount             int
	IsFavorite            bool
}

type itemPage struct {
	Items            []itemDTO
	TotalRecordCount int
	StartIndex       int
}

func (a API) libraryDTO(library sqlite.Library) itemDTO {
	collection := "movies"
	if library.Type == "series" {
		collection = "tvshows"
	}
	item := itemDTO{ID: library.ID, ServerID: a.serverID, Name: library.Name, Type: "CollectionFolder",
		IsFolder: true, ParentID: rootID, CollectionType: collection}
	a.setPrimary(&item, "library")
	item.BackdropImageTags = []string{item.ImageTags["Primary"]}
	item.ImageTags["Thumb"] = item.ImageTags["Primary"]
	return item
}

func (a API) setPrimary(item *itemDTO, source string) {
	item.ImageTags = map[string]string{"Primary": "v8-" + source + "-" + item.ID + media.ArtworkRevision(item.ID, false)}
	item.ImagePrimaryUrl = a.prefix + "/Items/" + item.ID + "/Images/Primary"
}

func (a API) itemDTO(entry sqlite.CatalogEntry) itemDTO {
	item := itemDTO{ID: entry.ID, ServerID: a.serverID, Name: entry.Title, Type: embyKinds[entry.Kind],
		IsFolder: entry.Kind == "series" || entry.Kind == "season", ParentID: entry.LibraryID,
		Overview: entry.Overview, ProductionYear: entry.Year, SeriesID: entry.SeriesID, SeriesName: entry.SeriesName,
		SeasonID: entry.SeasonID}
	if entry.ParentID != nil {
		item.ParentID = *entry.ParentID
	}
	switch entry.Kind {
	case "season":
		item.IndexNumber = entry.SeasonNumber
	case "episode":
		item.IndexNumber, item.ParentIndexNumber = entry.EpisodeNumber, entry.SeasonNumber
	}
	if entry.Kind == "episode" {
		a.setPrimary(&item, "episode")
		if media.ArtworkRevision(entry.ID, false) == "" {
			item.ImageTags["Primary"] += media.ArtworkRevision(entry.SeriesID, true) + media.ArtworkRevision(entry.SeriesID, false)
		}
		item.ImageTags["Thumb"] = item.ImageTags["Primary"]
	} else if entry.HasArtwork {
		a.setPrimary(&item, "local")
	} else if entry.Kind == "movie" || entry.Kind == "series" {
		a.setPrimary(&item, "fallback")
	}
	if entry.Kind == "movie" || entry.Kind == "series" {
		if revision := media.ArtworkRevision(entry.ID, true); revision != "" {
			item.BackdropImageTags = []string{"v8-backdrop-" + item.ID + revision}
		}
	}
	if !item.IsFolder {
		item.MediaType = "Video"
		item.RunTimeTicks = toTicks(entry.DurationMs)
		item.UserData = &userData{PlaybackPositionTicks: toTicks(entry.PositionMs), Played: entry.Completed}
		if entry.Completed {
			item.UserData.PlayCount = 1
		}
	}
	return item
}

func (a API) rootItem(w http.ResponseWriter, _ *http.Request, _ sqlite.User) {
	jsonResponse(w, itemDTO{ID: rootID, ServerID: a.serverID, Name: "Kino", Type: "Folder", IsFolder: true})
}

func (a API) views(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	libraries, err := a.catalog.ListLibraries(r.Context(), user)
	if err != nil {
		respondError(w, err)
		return
	}
	items := make([]itemDTO, 0, len(libraries))
	for _, library := range libraries {
		items = append(items, a.libraryDTO(library))
	}
	jsonResponse(w, itemPage{Items: items, TotalRecordCount: len(items)})
}

func (a API) item(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	id := r.PathValue("itemID")
	if id == rootID {
		a.rootItem(w, r, user)
		return
	}
	library, err := a.catalog.Library(r.Context(), user, id)
	if err == nil {
		jsonResponse(w, a.libraryDTO(library))
		return
	}
	if !errors.Is(err, sqlite.ErrNotFound) {
		respondError(w, err)
		return
	}
	items, _, err := a.catalog.Select(r.Context(), user, sqlite.CatalogSelection{ID: id, Recursive: true, Limit: 1})
	if err != nil {
		respondError(w, err)
		return
	}
	if len(items) == 0 {
		respondError(w, sqlite.ErrNotFound)
		return
	}
	jsonResponse(w, a.itemDTO(items[0]))
}

func catalogOptions(r *http.Request) sqlite.CatalogSelection {
	q := r.URL.Query()
	limit, err := strconv.Atoi(parameter(q, "Limit"))
	if err != nil || limit < 0 {
		limit = 100
	}
	offset, _ := strconv.Atoi(parameter(q, "StartIndex"))
	options := sqlite.CatalogSelection{ParentID: parameter(q, "ParentId"),
		Recursive: strings.EqualFold(parameter(q, "Recursive"), "true"),
		Search:    parameter(q, "SearchTerm"), Offset: max(offset, 0), Limit: min(limit, 500),
		Descending: strings.EqualFold(parameter(q, "SortOrder"), "Descending")}
	for _, want := range strings.Split(parameter(q, "IncludeItemTypes"), ",") {
		if want == "" {
			continue
		}
		for kind, label := range embyKinds {
			if strings.EqualFold(strings.TrimSpace(want), label) {
				options.Kinds = append(options.Kinds, kind)
				break
			}
		}
	}
	if len(options.Kinds) == 0 && parameter(q, "IncludeItemTypes") != "" {
		options.Kinds = []string{"unsupported"}
	}
	if len(options.Kinds) == 0 {
		switch strings.ToLower(parameter(q, "IsFolder")) {
		case "true":
			options.Kinds = []string{"series", "season"}
		case "false":
			options.Kinds = []string{"movie", "episode"}
		}
	}
	sortBy, _, _ := strings.Cut(parameter(q, "SortBy"), ",")
	switch strings.ToLower(sortBy) {
	case "datecreated":
		options.Sort = "recent"
	case "dateplayed":
		options.Sort = "played"
	case "indexnumber", "parentindexnumber":
		options.Sort = "episode"
	}
	if options.ParentID == rootID {
		options.ParentID = ""
	}
	return options
}

func (a API) list(w http.ResponseWriter, r *http.Request, user sqlite.User, options sqlite.CatalogSelection, array bool) {
	if options.ParentID != "" {
		if _, err := a.catalog.Library(r.Context(), user, options.ParentID); err == nil {
			options.LibraryID, options.ParentID = options.ParentID, ""
		} else if !errors.Is(err, sqlite.ErrNotFound) {
			respondError(w, err)
			return
		}
	}
	entries, total, err := a.catalog.Select(r.Context(), user, options)
	if err != nil {
		respondError(w, err)
		return
	}
	items := make([]itemDTO, 0, len(entries))
	for _, entry := range entries {
		items = append(items, a.itemDTO(entry))
	}
	if array {
		jsonResponse(w, items)
		return
	}
	jsonResponse(w, itemPage{Items: items, TotalRecordCount: total, StartIndex: options.Offset})
}

func (a API) searchHints(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	options := catalogOptions(r)
	options.Recursive = true
	entries, total, err := a.catalog.Select(r.Context(), user, options)
	if err != nil {
		respondError(w, err)
		return
	}
	hints := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		hints = append(hints, map[string]any{"Id": entry.ID, "ItemId": entry.ID, "Name": entry.Title, "Type": embyKinds[entry.Kind], "ProductionYear": entry.Year})
	}
	jsonResponse(w, map[string]any{"SearchHints": hints, "TotalRecordCount": total})
}

func (a API) items(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	options := catalogOptions(r)
	if options.ParentID == "" && !options.Recursive && options.Search == "" && len(options.Kinds) == 0 {
		a.views(w, r, user)
		return
	}
	if options.Search != "" {
		options.Recursive = true
	}
	a.list(w, r, user, options, false)
}

func (a API) latest(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	options := catalogOptions(r)
	options.Recursive, options.Sort, options.Descending = true, "recent", true
	if len(options.Kinds) == 0 {
		options.Kinds = []string{"movie", "episode"}
	}
	a.list(w, r, user, options, true)
}

func (a API) resume(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	options := catalogOptions(r)
	options.Recursive, options.Resume, options.Sort, options.Descending = true, true, "played", true
	a.list(w, r, user, options, false)
}

func (a API) seasons(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	options := catalogOptions(r)
	options.ParentID, options.Kinds, options.Recursive, options.Sort = r.PathValue("itemID"), []string{"season"}, false, "episode"
	a.list(w, r, user, options, false)
}

func (a API) episodes(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	options := catalogOptions(r)
	seriesID := r.PathValue("itemID")
	options.ParentID, options.Kinds, options.Recursive, options.Sort = seriesID, []string{"episode"}, true, "episode"
	if seasonID := parameter(r.URL.Query(), "SeasonId"); seasonID != "" {
		season, err := a.catalog.Detail(r.Context(), user, seasonID)
		if err != nil {
			respondError(w, err)
			return
		}
		if season.Kind != "season" || season.ParentID == nil || *season.ParentID != seriesID {
			respondError(w, sqlite.ErrNotFound)
			return
		}
		options.ParentID, options.Recursive = seasonID, false
	}
	a.list(w, r, user, options, false)
}

func (a API) serverDomains(w http.ResponseWriter, _ *http.Request, _ sqlite.User) {
	jsonResponse(w, []string{})
}

func (a API) counts(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	counts := map[string]int{"MovieCount": 0, "SeriesCount": 0, "EpisodeCount": 0, "SeasonCount": 0}
	for kind, field := range map[string]string{"movie": "MovieCount", "series": "SeriesCount", "episode": "EpisodeCount", "season": "SeasonCount"} {
		_, total, err := a.catalog.Select(r.Context(), user, sqlite.CatalogSelection{Kinds: []string{kind}, Recursive: true, Limit: 1})
		if err != nil {
			respondError(w, err)
			return
		}
		counts[field] = total
	}
	jsonResponse(w, counts)
}

func (a API) nextUp(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	options := catalogOptions(r)
	options.Recursive, options.Resume, options.Limit = true, true, min(options.Limit, 20)
	if options.Limit == 0 {
		options.Limit = 20
	}
	a.list(w, r, user, options, false)
}

func (a API) similar(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	item, err := a.catalog.Detail(r.Context(), user, r.PathValue("itemID"))
	if err != nil {
		respondError(w, err)
		return
	}
	entries, _, err := a.catalog.Select(r.Context(), user, sqlite.CatalogSelection{LibraryID: item.LibraryID, Kinds: []string{item.Kind}, Recursive: true, Limit: 20})
	if err != nil {
		respondError(w, err)
		return
	}
	items := make([]itemDTO, 0, len(entries))
	for _, entry := range entries {
		if entry.ID != item.ID {
			items = append(items, a.itemDTO(entry))
		}
	}
	jsonResponse(w, itemPage{Items: items, TotalRecordCount: len(items)})
}
