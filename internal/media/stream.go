package media

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

type Stream struct {
	File        *os.File
	Info        os.FileInfo
	ContentType string
	ETag        string
	Root        string
	Relative    string
}

var singleByteRange = regexp.MustCompile("^bytes=([0-9]*)-([0-9]*)$")

func validSingleRange(value string) bool {
	if value == "" {
		return true
	}
	parts := singleByteRange.FindStringSubmatch(strings.TrimSpace(value))
	if parts == nil || (parts[1] == "" && parts[2] == "") {
		return false
	}
	if parts[1] == "" {
		suffix, err := strconv.ParseInt(parts[2], 10, 64)
		return err == nil && suffix > 0
	}
	return true
}

// OpenStream confines every path resolution, including symlinks, to root.
// Nonblocking open lets us reject named pipes without waiting for a writer.
func OpenStream(root, relative, contentType string) (*Stream, error) {
	if !filepath.IsLocal(relative) || strings.Contains(relative, "\\") {
		return nil, ErrPathOutsideRoot
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	file, err := dir.OpenFile(relative, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("media must be a regular file")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// Derive validators from the opened file rather than potentially stale scan metadata.
	etag := strconv.Quote(fmt.Sprintf("%x-%x", info.ModTime().UnixNano(), info.Size()))
	return &Stream{File: file, Info: info, ContentType: contentType, ETag: etag, Root: root, Relative: relative}, nil
}

func (s *Stream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", s.ContentType)
	w.Header().Set("ETag", s.ETag)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Accept-Ranges", "bytes")
	if r.Method == http.MethodHead {
		r = r.Clone(r.Context())
		r.Header.Del("Range")
	} else if !validSingleRange(strings.Join(r.Header.Values("Range"), ",")) || (s.Info.Size() == 0 && r.Header.Get("Range") != "") {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", s.Info.Size()))
		http.Error(w, "one valid byte range is required", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	http.ServeContent(rangeResponse{ResponseWriter: w, size: s.Info.Size()}, r, "media", s.Info.ModTime(), s.File)
}

// ServeContent includes Content-Range for unsatisfiable ranges. Supply it for
// malformed ranges as well so all 416 responses follow our v1 contract.
type rangeResponse struct {
	http.ResponseWriter
	size int64
}

func (w rangeResponse) WriteHeader(status int) {
	if status == http.StatusRequestedRangeNotSatisfiable {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", w.size))
	}
	w.ResponseWriter.WriteHeader(status)
}
