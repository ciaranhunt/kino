package v1

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"kino/internal/store/sqlite"
	"kino/migrations"
)

func TestHealthEndpointAfterMigrations(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := sqlite.Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	handler := RequestID(NewRouter(store.DB))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/healthz", nil))
	if response.Code != http.StatusOK || response.Header().Get("X-Request-ID") == "" {
		t.Fatalf("health response status/header = %d / %q", response.Code, response.Header().Get("X-Request-ID"))
	}
}

func TestHealthEndpointReturnsUnavailableWithoutDatabase(t *testing.T) {
	handler := RequestID(NewRouter((*sql.DB)(nil)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/healthz", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}
