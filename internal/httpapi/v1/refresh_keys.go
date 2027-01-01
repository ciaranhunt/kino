package v1

import (
	"errors"
	"net/http"

	"kino/internal/store/sqlite"
)

func (a *API) refreshKeys(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) || (r.Method != http.MethodGet && !checkCSRF(w, r)) {
		return
	}
	ctx := r.Context()
	var err error
	switch r.Method {
	case http.MethodGet:
		var keys []sqlite.RefreshKey
		keys, err = sqlite.ListRefreshKeys(ctx, a.db)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"items": keys})
			return
		}
	case http.MethodPost:
		var body struct {
			Name      string                  `json:"name"`
			Libraries []sqlite.RefreshLibrary `json:"libraries"`
		}
		if !decodeJSON(w, r, &body) {
			return
		}
		var key sqlite.RefreshKey
		var token string
		key, token, err = sqlite.CreateRefreshKey(ctx, a.db, body.Name, body.Libraries)
		if err == nil {
			writeJSON(w, http.StatusCreated, struct {
				sqlite.RefreshKey
				Token string `json:"token"`
			}{key, token})
			return
		}
	case http.MethodDelete:
		err = sqlite.DeleteRefreshKey(ctx, a.db, r.PathValue("id"))
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	switch {
	case errors.Is(err, sqlite.ErrInvalidRefreshKey):
		WriteError(w, 400, "invalid_refresh_key", "请检查密钥名称、媒体库和目录映射", RequestIDFromContext(ctx))
	case errors.Is(err, sqlite.ErrNotFound):
		WriteError(w, 404, "not_found", "刷新密钥不存在", RequestIDFromContext(ctx))
	default:
		WriteError(w, 500, "storage_error", "刷新密钥操作失败", RequestIDFromContext(ctx))
	}
}
