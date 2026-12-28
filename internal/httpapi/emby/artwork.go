package emby

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"strings"
	"time"

	"kino/internal/media"
	"kino/internal/store/sqlite"
)

var covers = map[string][]byte{
	"movies": coverPNG(960, 540, false),
	"series": coverPNG(960, 540, true),
	"movie":  coverPNG(480, 720, false),
	"show":   coverPNG(480, 720, true),
}

func coverPNG(width, height int, television bool) []byte {
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	paint := func(rect image.Rectangle, ink color.RGBA) {
		draw.Draw(canvas, rect, image.NewUniform(ink), image.Point{}, draw.Src)
	}
	for row := 0; row < height; row++ {
		shade := uint8(90 * (height - row) / height)
		ink := color.RGBA{32 + shade, 24 + shade/2, 68 + shade, 255}
		if television {
			ink = color.RGBA{12, 36 + shade, 54 + shade, 255}
		}
		paint(image.Rect(0, row, width, row+1), ink)
	}
	white := color.RGBA{243, 248, 255, 255}
	dark := color.RGBA{24, 30, 54, 255}
	center := image.Pt(width/2, height/2)
	paint(image.Rect(-144, -96, 144, 96).Add(center), white)
	paint(image.Rect(-130, -82, 130, 82).Add(center), dark)
	if television {
		paint(image.Rect(-10, 96, 10, 113).Add(center), white)
		paint(image.Rect(-68, 113, 68, 125).Add(center), white)
	} else {
		for column := -120; column < 120; column += 32 {
			for _, row := range []int{-74, 60} {
				paint(image.Rect(column, row, column+16, row+14).Add(center), white)
			}
		}
	}
	for offset := -42; offset <= 42; offset++ {
		span := max(offset, -offset)
		paint(image.Rect(-26, offset, 46-span*5/3, offset+1).Add(center), white)
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, canvas); err != nil {
		panic(err)
	}
	return encoded.Bytes()
}

var decoders = make(chan struct{}, 2)

func validCover(file io.ReadSeeker) bool {
	config, _, err := image.DecodeConfig(file)
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 12_000_000/config.Height {
		return false
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return false
	}
	decoders <- struct{}{}
	defer func() { <-decoders }()
	if _, _, err = image.Decode(file); err != nil {
		return false
	}
	_, err = file.Seek(0, io.SeekStart)
	return err == nil
}

func (a API) artwork(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	switch strings.ToLower(r.PathValue("imageType")) {
	case "primary", "thumb", "backdrop":
	default:
		respondError(w, sqlite.ErrNotFound)
		return
	}
	id := r.PathValue("itemID")
	library, err := a.catalog.Library(r.Context(), user, id)
	key := library.Type
	if err == nil {
		if root, name, ok := media.CachedPoster("library-"+library.Type, library.ID); ok {
			file, kind, etag, openErr := media.OpenArtwork(root, name)
			if openErr == nil {
				defer file.Close()
				if validCover(file) {
					serveCover(w, r, kind, etag, file)
					return
				}
			}
		}
	}
	if errors.Is(err, sqlite.ErrNotFound) {
		item, err := a.catalog.Detail(r.Context(), user, id)
		if err != nil {
			respondError(w, err)
			return
		}
		key = "show"
		if item.Kind == "movie" {
			key = "movie"
		}
		if strings.EqualFold(r.PathValue("imageType"), "backdrop") && serveBackdrop(w, r, item) {
			return
		}
		if item.HasArtwork && (item.Kind != "episode" || media.ArtworkRevision(id, false) != "" || !a.sharedSeasonPoster(r, item)) {
			file, kind, etag, err := a.catalog.Artwork(r.Context(), user, id)
			if err == nil {
				defer file.Close()
				if validCover(file) {
					serveCover(w, r, kind, etag, file)
					return
				}
			} else if !errors.Is(err, sqlite.ErrNotFound) {
				respondError(w, err)
				return
			}
		}
		if item.Kind == "episode" && a.episodeFallback(w, r, user, item) {
			return
		}
	} else if err != nil {
		respondError(w, err)
		return
	}
	serveCover(w, r, "image/png", `"kino-v6-`+key+`"`, bytes.NewReader(covers[key]))
}

func (a API) sharedSeasonPoster(r *http.Request, item sqlite.MediaItem) bool {
	if item.ParentID == nil {
		return false
	}
	local, err := sqlite.GetArtworkPath(r.Context(), a.catalog.DB, item.ID)
	if err != nil || local == "" {
		return false
	}
	season, err := sqlite.GetArtworkPath(r.Context(), a.catalog.DB, *item.ParentID)
	return err == nil && local == season
}

func (a API) episodeFallback(w http.ResponseWriter, r *http.Request, user sqlite.User, item sqlite.MediaItem) bool {
	for _, kind := range []string{"season", "series"} {
		if item.ParentID == nil {
			return false
		}
		parent, err := sqlite.GetMediaItem(r.Context(), a.catalog.DB, *item.ParentID)
		if err != nil || parent.Kind != kind || parent.LibraryID != item.LibraryID {
			return false
		}
		item = parent
	}
	if serveBackdrop(w, r, item) {
		return true
	}
	file, kind, etag, err := a.catalog.Artwork(r.Context(), user, item.ID)
	if err != nil {
		return false
	}
	defer file.Close()
	if !validCover(file) {
		return false
	}
	serveCover(w, r, kind, etag, file)
	return true
}

func serveBackdrop(w http.ResponseWriter, r *http.Request, item sqlite.MediaItem) bool {
	root, name, ok := media.CachedBackdrop(item.Kind, item.ID)
	if !ok {
		return false
	}
	file, kind, etag, err := media.OpenArtwork(root, name)
	if err != nil {
		return false
	}
	defer file.Close()
	if !validCover(file) {
		return false
	}
	serveCover(w, r, kind, etag, file)
	return true
}

func serveCover(w http.ResponseWriter, r *http.Request, kind, etag string, source io.ReadSeeker) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "artwork", time.Time{}, source)
}
