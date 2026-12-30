package v1

import (
	"net/http"

	"kino/internal/auth"
	"kino/internal/autosync"
	"kino/internal/config"
)

type syncResponse struct {
	Enabled bool `json:"enabled"`
	autosync.Status
}

func (a *API) syncStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	dir := config.SyncDir()
	if dir == "" {
		writeJSON(w, http.StatusOK, syncResponse{Status: autosync.Status{State: "disabled"}})
		return
	}
	status, err := autosync.Read(dir)
	if err != nil {
		WriteError(w, http.StatusServiceUnavailable, "sync_unavailable", "无法读取同步状态", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, syncResponse{Enabled: true, Status: status})
}

func (a *API) requestSync(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, http.StatusForbidden, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	dir := config.SyncDir()
	if dir == "" {
		WriteError(w, http.StatusServiceUnavailable, "sync_disabled", "元数据同步未启用", RequestIDFromContext(r.Context()))
		return
	}
	accepted, err := autosync.Request(dir)
	if err != nil {
		WriteError(w, http.StatusServiceUnavailable, "sync_unavailable", "无法提交同步请求", RequestIDFromContext(r.Context()))
		return
	}
	if !accepted {
		WriteError(w, http.StatusConflict, "sync_busy", "已有同步任务正在排队或执行", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, http.StatusAccepted, syncResponse{Enabled: true, Status: autosync.Status{State: "queued"}})
}
