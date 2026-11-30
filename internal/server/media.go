package server

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"immich-social-view/internal/immich"
	"immich-social-view/internal/scope"
)

var mediaKinds = map[string]immich.MediaKind{
	"thumbnail": immich.MediaThumbnail,
	"preview":   immich.MediaPreview,
	"original":  immich.MediaOriginal,
	"video":     immich.MediaVideo,
}

// passResponseHeaders are copied from Immich's media responses.
var passResponseHeaders = []string{
	"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges",
	"ETag", "Last-Modified", "Content-Disposition",
}

// handleMedia proxies binary media for in-scope assets only. Anything not
// currently in the tag gets the same 404 as an unknown id, so the proxy can
// not be used to probe or read the rest of the library.
func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(r.PathValue("id"))
	kind, ok := mediaKinds[r.PathValue("kind")]
	if !ok || !immich.IsUUID(id) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	res, err := s.Scope.Check(r.Context(), id)
	if res.Status == scope.Unavailable {
		s.logger("proxy").Error("scope check", "asset", id, "err", err)
		writeError(w, http.StatusBadGateway, "Immich unavailable")
		return
	}
	if !res.Status.Valid() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if kind == immich.MediaVideo && res.Asset != nil && res.Asset.Type != "VIDEO" {
		writeError(w, http.StatusNotFound, "not a video")
		return
	}
	resp, err := s.Immich.OpenMedia(r.Context(), id, kind, r.Header)
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			return
		}
		s.logger("proxy").Error("media proxy", "asset", id, "err", err)
		writeError(w, http.StatusBadGateway, "Immich unavailable")
		return
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK, resp.StatusCode == http.StatusPartialContent,
		resp.StatusCode == http.StatusNotModified, resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusBadRequest:
		s.Scope.Forget(id)
		writeError(w, http.StatusNotFound, "not found")
		return
	default:
		s.logger("proxy").Error("media proxy upstream", "asset", id, "status", resp.StatusCode)
		writeError(w, http.StatusBadGateway, "Immich error")
		return
	}
	h := w.Header()
	for _, k := range passResponseHeaders {
		if v := resp.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	// Private: media is behind login. Short max-age keeps revocation
	// (untag/delete in Immich) effective within minutes.
	h.Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		io.Copy(w, resp.Body)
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
