package v1

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStreamEmptyFileAndRange(t *testing.T) {
	s, id, root := streamFixture(t)
	var relative string
	if err := s.store.DB.QueryRow("SELECT relative_path FROM media_files WHERE media_item_id=? LIMIT 1", id).Scan(&relative); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(root, relative), 0); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/items/" + id + "/stream"
	for _, method := range []string{"GET", "HEAD"} {
		res := streamRequest(s.handler, method, path, "", s.admin, nil)
		if res.Code != 200 || res.Header().Get("Content-Length") != "0" || res.Body.Len() != 0 {
			t.Fatalf("%s empty=%d headers=%v body=%q", method, res.Code, res.Header(), res.Body.String())
		}
	}
	for _, value := range []string{"bytes=0-", "bytes=-3"} {
		res := streamRequest(s.handler, "GET", path, value, s.admin, nil)
		if res.Code != 416 || res.Header().Get("Content-Range") != "bytes */0" {
			t.Fatalf("empty range=%d headers=%v", res.Code, res.Header())
		}
	}
}
