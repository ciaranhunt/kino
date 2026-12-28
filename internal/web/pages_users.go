package web

import (
	"net/http"

	"kino/internal/app"
)

func (h handler) adminUsers(w http.ResponseWriter, r *http.Request) {
	if h.sessions == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	userID, err := h.sessions.UserID(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if _, err := (app.Authorizer{DB: h.db}).RequireAdministratorID(r.Context(), userID); err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	h.setCSRF(w)
	h.render(w)
}
