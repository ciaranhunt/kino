package v1

import (
	"kino/internal/app"
	"net/http"
)

func (a *API) getStream(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	stream, err := (app.PlaybackService{DB: a.db}).Stream(r.Context(), user, r.PathValue("itemID"))
	if err != nil {
		a.playbackError(w, r, err)
		return
	}
	defer stream.File.Close()
	stream.ServeHTTP(w, r)
}
