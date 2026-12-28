package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveWithinRootRejectsTraversalAndSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "movie.mkv")
	if err := os.WriteFile(inside, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveWithinRoot(root, "movie.mkv")
	if err != nil || resolved != inside {
		t.Fatalf("resolve=%q err=%v", resolved, err)
	}
	if _, err := ResolveWithinRoot(root, "../private.mkv"); !errors.Is(err, ErrPathOutsideRoot) {
		t.Fatalf("traversal error=%v", err)
	}
	outside := filepath.Join(t.TempDir(), "secret.mkv")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape.mkv")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ResolveWithinRoot(root, "escape.mkv"); !errors.Is(err, ErrPathOutsideRoot) {
		t.Fatalf("symlink escape error=%v", err)
	}
}
