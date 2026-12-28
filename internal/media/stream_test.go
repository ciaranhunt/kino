package media

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestOpenStreamUsesCurrentFileAndConfinesSymlinks(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "movie.mp4")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	stream, err := OpenStream(root, "movie.mp4", "video/mp4")
	if err != nil {
		t.Fatal(err)
	}
	old := stream.ETag
	stream.File.Close()
	if err := os.WriteFile(path, []byte("replacement content"), 0600); err != nil {
		t.Fatal(err)
	}
	modified := time.Now().Add(time.Second)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	stream, err = OpenStream(root, "movie.mp4", "video/mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.File.Close()
	if stream.ETag == old || stream.Info.Size() != 19 {
		t.Fatalf("stale file metadata: %+v", stream)
	}
	if err := os.Symlink("movie.mp4", filepath.Join(root, "alias.mp4")); err != nil {
		t.Fatal(err)
	}
	alias, err := OpenStream(root, "alias.mp4", "video/mp4")
	if err != nil {
		t.Fatal(err)
	}
	alias.File.Close()
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape.mp4")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "pipe.mp4"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"../outside.mp4", outside, "escape.mp4", "pipe.mp4", ".", "missing.mp4"} {
		if opened, err := OpenStream(root, relative, "video/mp4"); err == nil {
			opened.File.Close()
			t.Fatalf("opened unsafe path %q", relative)
		}
	}
}
