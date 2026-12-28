package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkCatalog10K measures the in-process HTTP/JSON path over a fixed 10,000-item catalog.
// Setup and the full pagination integrity walk are excluded from the timed benchmark loops.
func BenchmarkCatalog10K(b *testing.B) {
	s := newCatalogTestServerAt(b, filepath.Join(b.TempDir(), "kino.db"))
	if _, err := s.store.DB.ExecContext(context.Background(), `DELETE FROM media_items WHERE library_id=?`, s.libraryID); err != nil {
		b.Fatal(err)
	}
	tx, err := s.store.DB.Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO media_items(id,library_id,kind,title,sort_title,metadata_source,created_at,updated_at) VALUES(?,?,'movie',?,?,'filename',?,?)`)
	if err != nil {
		b.Fatal(err)
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	for i := 0; i < 10000; i++ {
		title := fmt.Sprintf("Movie %05d", i)
		if _, err := stmt.Exec(fmt.Sprintf("movie-%05d", i), s.libraryID, title, title, stamp, stamp); err != nil {
			b.Fatal(err)
		}
	}
	if err := stmt.Close(); err != nil {
		b.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	base := "/api/v1/libraries/" + s.libraryID + "/items?limit=50"
	assertWalk10K(b, s, base)
	cases := []struct{ name, path string }{
		{"directory_first_page", base},
		{"search_last_title", base + "&query=movie%2009999"},
		{"search_no_match", base + "&query=no-such-title"},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				req := httptest.NewRequest(http.MethodGet, c.path, nil)
				req.AddCookie(s.admin)
				res := httptest.NewRecorder()
				s.handler.ServeHTTP(res, req)
				if res.Code != http.StatusOK {
					b.Fatalf("status=%d: %s", res.Code, res.Body.String())
				}
			}
		})
	}
}

func assertWalk10K(b *testing.B, s *catalogTestServer, base string) {
	b.Helper()
	path := base
	seen := make(map[string]bool, 10000)
	for {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(s.admin)
		res := httptest.NewRecorder()
		s.handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			b.Fatalf("pagination status=%d: %s", res.Code, res.Body.String())
		}
		var page struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil {
			b.Fatal(err)
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				b.Fatalf("duplicate item %s during page walk", item.ID)
			}
			seen[item.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		path = base + "&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	if len(seen) != 10000 {
		b.Fatalf("pagination visited %d items; want 10000", len(seen))
	}
}
