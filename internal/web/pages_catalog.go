package web

import (
	"kino/internal/app"
	"net/http"
)

func (h handler) catalogPage(w http.ResponseWriter, r *http.Request) {
	h.renderCatalogPage(w, r, false)
}

func (h handler) renderCatalogPage(w http.ResponseWriter, r *http.Request, player bool) {
	if h.sessions == nil {
		http.Redirect(w, r, "/login", 303)
		return
	}
	id, err := h.sessions.UserID(r)
	if err != nil {
		http.Redirect(w, r, "/login", 303)
		return
	}
	user, err := (app.Authorizer{DB: h.db}).CurrentUser(r.Context(), id)
	if err != nil {
		http.Redirect(w, r, "/login", 303)
		return
	}
	service := app.CatalogService{DB: h.db}
	if id := r.PathValue("libraryID"); id != "" {
		if _, err := service.Library(r.Context(), user, id); err != nil {
			http.NotFound(w, r)
			return
		}
	}

	if id := r.PathValue("itemID"); id != "" {
		var err error
		if player {
			_, err = (app.PlaybackService{DB: h.db}).Item(r.Context(), user, id)
		} else {
			_, err = service.Detail(r.Context(), user, id)
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	h.setCSRF(w)
	h.render(w)
}
