package web

import "net/http"

func (h handler) playerPage(w http.ResponseWriter, r *http.Request) {
	h.renderCatalogPage(w, r, true)
}
