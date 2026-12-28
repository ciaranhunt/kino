package v1

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"kino/internal/app"
	"kino/internal/auth"
	"kino/internal/store/sqlite"
)

type userAdminJSON struct {
	ID         string   `json:"id"`
	Username   string   `json:"username"`
	Role       string   `json:"role"`
	Enabled    bool     `json:"enabled"`
	LibraryIDs []string `json:"libraryIds"`
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	service := app.UserService{DB: a.db}
	users, err := service.List(r.Context())
	if err != nil {
		WriteError(w, 500, "storage_error", "could not list users", RequestIDFromContext(r.Context()))
		return
	}
	items := make([]userAdminJSON, 0, len(users))
	for _, entry := range users {
		grants, err := service.Grants(r.Context(), entry.ID)
		if err != nil {
			WriteError(w, 500, "storage_error", "could not list library grants", RequestIDFromContext(r.Context()))
			return
		}
		items = append(items, adminUserJSON(entry, grants))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if !checkCSRF(w, r) {
		return
	}
	var request struct {
		Username   string   `json:"username"`
		Password   string   `json:"password"`
		LibraryIDs []string `json:"libraryIds"`
	}
	if !decodeStrictJSON(w, r, &request) {
		return
	}
	created, grants, err := (app.UserService{DB: a.db}).Create(r.Context(), request.Username, request.Password, request.LibraryIDs)
	switch {
	case errors.Is(err, app.ErrInvalidUser):
		WriteError(w, http.StatusUnprocessableEntity, "validation_error", err.Error(), RequestIDFromContext(r.Context()))
	case errors.Is(err, app.ErrUserExists):
		WriteError(w, http.StatusConflict, "user_exists", "username already exists", RequestIDFromContext(r.Context()))
	case err != nil:
		WriteError(w, http.StatusInternalServerError, "storage_error", "could not create user", RequestIDFromContext(r.Context()))
	default:
		writeJSON(w, http.StatusCreated, adminUserJSON(created, grants))
	}
}

func (a *API) updateUser(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if !checkCSRF(w, r) {
		return
	}
	var raw map[string]json.RawMessage
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_json", "request body is invalid", RequestIDFromContext(r.Context()))
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		WriteError(w, http.StatusBadRequest, "invalid_json", "one JSON object is required", RequestIDFromContext(r.Context()))
		return
	}
	var request struct {
		Enabled    *bool    `json:"enabled"`
		LibraryIDs []string `json:"libraryIds"`
	}
	for key, value := range raw {
		switch key {
		case "enabled":
			if string(value) == "null" {
				WriteError(w, http.StatusBadRequest, "invalid_json", "enabled must be a boolean", RequestIDFromContext(r.Context()))
				return
			}
			var enabled bool
			if err := json.Unmarshal(value, &enabled); err != nil {
				WriteError(w, http.StatusBadRequest, "invalid_json", "enabled must be a boolean", RequestIDFromContext(r.Context()))
				return
			}
			request.Enabled = &enabled
		case "libraryIds":
			if string(value) == "null" {
				WriteError(w, http.StatusBadRequest, "invalid_json", "libraryIds must be an array", RequestIDFromContext(r.Context()))
				return
			}
			if err := json.Unmarshal(value, &request.LibraryIDs); err != nil {
				WriteError(w, http.StatusBadRequest, "invalid_json", "libraryIds must be an array of strings", RequestIDFromContext(r.Context()))
				return
			}
		default:
			WriteError(w, http.StatusBadRequest, "invalid_json", "unknown field", RequestIDFromContext(r.Context()))
			return
		}
	}
	setGrants := request.LibraryIDs != nil
	updated, grants, err := (app.UserService{DB: a.db}).Update(r.Context(), r.PathValue("userID"), app.UserUpdate{
		Enabled:    request.Enabled,
		LibraryIDs: request.LibraryIDs,
		SetGrants:  setGrants,
	})
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		WriteError(w, http.StatusNotFound, "not_found", "user not found", RequestIDFromContext(r.Context()))
	case errors.Is(err, app.ErrInvalidUser):
		WriteError(w, http.StatusUnprocessableEntity, "validation_error", err.Error(), RequestIDFromContext(r.Context()))
	case errors.Is(err, app.ErrProtectedAccount):
		WriteError(w, http.StatusUnprocessableEntity, "protected_account", err.Error(), RequestIDFromContext(r.Context()))
	case err != nil:
		WriteError(w, http.StatusInternalServerError, "storage_error", "could not update user", RequestIDFromContext(r.Context()))
	default:
		writeJSON(w, http.StatusOK, adminUserJSON(updated, grants))
	}
}

func adminUserJSON(user sqlite.User, libraryIDs []string) userAdminJSON {
	if libraryIDs == nil {
		libraryIDs = []string{}
	}
	return userAdminJSON{ID: user.ID, Username: user.Name, Role: user.Role, Enabled: user.Enabled, LibraryIDs: libraryIDs}
}

func checkCSRF(w http.ResponseWriter, r *http.Request) bool {
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, http.StatusForbidden, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return false
	}
	return true
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_json", "request body is invalid", RequestIDFromContext(r.Context()))
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		WriteError(w, http.StatusBadRequest, "invalid_json", "one JSON object is required", RequestIDFromContext(r.Context()))
		return false
	}
	return true
}
