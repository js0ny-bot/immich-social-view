package server

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"immich-social-view/internal/backend"
)

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	name, id, valid := backend.SplitRef(r.PathValue("id"))
	source := s.Sources[name]
	kind := backend.Kind(r.PathValue("kind"))
	switch kind {
	case backend.Thumbnail, backend.Preview, backend.Original, backend.Video:
	default:
		valid = false
	}
	if !valid || source == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	err := source.ServeMedia(w, r, id, kind)
	switch {
	case err == nil, r.Context().Err() != nil:
	case errors.Is(err, backend.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	default:
		s.logger("media").Error("read media", "source", name, "asset", id, "err", err)
		writeError(w, http.StatusBadGateway, "media source unavailable")
	}
}

// staticHandler serves the embedded single-page app; unknown paths fall
// back to index.html.
func (s *Server) staticHandler() http.Handler {
	if s.Static == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "frontend not built (run `make web`)", http.StatusNotFound)
		})
	}
	fileServer := http.FileServerFS(s.Static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(s.Static, p); err != nil || st.IsDir() {
			p = "index.html"
		}
		if _, err := fs.Stat(s.Static, "index.html"); err != nil {
			http.Error(w, "frontend not built (run `make web`)", http.StatusNotFound)
			return
		}
		if p == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, s.Static, "index.html")
			return
		}
		if strings.HasPrefix(p, "assets/") { // vite's hashed filenames
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		fileServer.ServeHTTP(w, r)
	})
}
