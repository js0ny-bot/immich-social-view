// Package server wires the HTTP API, media sources and embedded frontend.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	gmhtml "github.com/yuin/goldmark/renderer/html"

	"immich-social-view/internal/backend"
	"immich-social-view/internal/logx"
	"immich-social-view/internal/store"
)

const (
	MaxBodyRunes     = 10000
	MaxAssetsPerPost = 50
)

type Server struct {
	Store         *store.Store
	Sources       map[string]backend.Source
	DefaultSource string
	Auth          *Auth
	Static        fs.FS // built frontend (index.html at root); may be nil
	Log           *slog.Logger

	md goldmark.Markdown
}

func (s *Server) Handler() http.Handler {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	s.md = goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithRendererOptions(gmhtml.WithHardWraps()), // raw HTML stays escaped (no WithUnsafe)
	)

	api := http.NewServeMux()
	api.HandleFunc("GET /api/config", s.handleConfig)
	api.HandleFunc("GET /api/assets", func(w http.ResponseWriter, r *http.Request) {
		s.handleAssets(w, r, s.DefaultSource)
	})
	api.HandleFunc("GET /api/tag-assets", func(w http.ResponseWriter, r *http.Request) {
		s.handleAssets(w, r, backend.ImmichName)
	})
	api.HandleFunc("GET /api/posts", s.handleListPosts)
	api.HandleFunc("POST /api/posts", s.handleCreatePost)
	api.HandleFunc("GET /api/posts/{id}", s.handleGetPost)
	api.HandleFunc("PUT /api/posts/{id}", s.handleUpdatePost)
	api.HandleFunc("DELETE /api/posts/{id}", s.handleDeletePost)
	api.HandleFunc("GET /media/{id}/{kind}", s.handleMedia)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/session", s.handleSession)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	protected := s.Auth.Require(api)
	mux.Handle("/api/", protected)
	mux.Handle("/media/", protected)
	mux.Handle("/", s.staticHandler())
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/media/") {
			// Originals may be SVG/HTML-ish; never let them run script here.
			h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
		} else {
			h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		}
		next.ServeHTTP(w, r)
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// ---- auth endpoints ----

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-ISV") != "1" {
		writeError(w, http.StatusForbidden, "missing X-ISV header")
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return
	}
	if !s.Auth.Login(w, in.Password) {
		s.logger("auth.login").Warn("failed login", "remote", r.RemoteAddr)
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-ISV") != "1" {
		writeError(w, http.StatusForbidden, "missing X-ISV header")
		return
	}
	s.Auth.Logout(w)
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": s.Auth.Authenticated(r)})
}

// ---- views ----

type PostView struct {
	ID        int64           `json:"id"`
	Body      string          `json:"body"`
	Format    string          `json:"format"`
	HTML      string          `json:"html"`
	Assets    []backend.Asset `json:"assets"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

func (s *Server) render(p *store.Post) string {
	if p.Format == store.FormatPlain {
		return "<p>" + strings.ReplaceAll(html.EscapeString(p.Body), "\n", "<br>") + "</p>"
	}
	var buf bytes.Buffer
	if err := s.md.Convert([]byte(p.Body), &buf); err != nil {
		return "<p>" + html.EscapeString(p.Body) + "</p>"
	}
	return buf.String()
}

func (s *Server) postViews(r *http.Request, posts []*store.Post) []PostView {
	var ids []string
	for _, p := range posts {
		ids = append(ids, p.AssetIDs...)
	}
	res := s.checkAssets(r, ids)
	out := make([]PostView, 0, len(posts))
	for _, p := range posts {
		v := PostView{ID: p.ID, Body: p.Body, Format: string(p.Format), HTML: s.render(p),
			CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, Assets: make([]backend.Asset, 0, len(p.AssetIDs))}
		for _, id := range p.AssetIDs {
			v.Assets = append(v.Assets, res[id])
		}
		out = append(out, v)
	}
	return out
}

// ---- API ----

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{
		"mediaSource": s.DefaultSource,
		"limits":      map[string]int{"bodyChars": MaxBodyRunes, "assetsPerPost": MaxAssetsPerPost},
	}
	if im, ok := s.Sources[s.DefaultSource].(*backend.Immich); ok {
		t, err := im.Tag(r.Context())
		if err != nil {
			s.logger("api").Error("resolve tag", "err", err)
			writeError(w, http.StatusBadGateway, "cannot reach Immich or resolve tag")
			return
		}
		out["tag"] = map[string]string{"id": t.ID, "name": t.Name, "value": t.Value}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAssets(w http.ResponseWriter, r *http.Request, name string) {
	source := s.Sources[name]
	items := []backend.Asset{}
	var next string
	if source != nil {
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		if size <= 0 || size > 500 {
			size = 100
		}
		assets, cursor, err := source.List(r.Context(), r.URL.Query().Get("cursor"), size)
		switch {
		case errors.Is(err, backend.ErrInvalidCursor):
			writeError(w, http.StatusBadRequest, "invalid media cursor")
			return
		case err != nil:
			s.logger("api").Error("list media", "source", name, "err", err)
			writeError(w, http.StatusBadGateway, "media source unavailable")
			return
		}
		for _, asset := range assets {
			asset.ID = backend.Ref(name, asset.ID)
			items = append(items, asset)
		}
		next = cursor
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextCursor": next})
}

func (s *Server) checkAssets(r *http.Request, refs []string) map[string]backend.Asset {
	bySource := make(map[string][]string)
	checked := make(map[string]backend.Asset, len(refs))
	for _, ref := range refs {
		name, id, valid := backend.SplitRef(ref)
		if valid && s.Sources[name] != nil {
			bySource[name] = append(bySource[name], id)
		}
	}
	results := make(map[string]map[string]backend.Asset, len(bySource))
	for name, ids := range bySource {
		results[name] = s.Sources[name].CheckMany(r.Context(), ids)
	}
	for _, ref := range refs {
		name, id, _ := backend.SplitRef(ref)
		asset, ok := results[name][id]
		if !ok {
			asset.Status = backend.Unavailable
		}
		asset.ID = ref
		checked[ref] = asset
	}
	return checked
}

func encodeCursor(c *store.Cursor) string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf("%d_%d", c.CreatedAt, c.ID)
}

func decodeCursor(s string) (*store.Cursor, error) {
	if s == "" {
		return nil, nil
	}
	a, b, ok := strings.Cut(s, "_")
	if !ok {
		return nil, errors.New("bad cursor")
	}
	ca, err1 := strconv.ParseInt(a, 10, 64)
	id, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil {
		return nil, errors.New("bad cursor")
	}
	return &store.Cursor{CreatedAt: ca, ID: id}, nil
}

func (s *Server) handleListPosts(w http.ResponseWriter, r *http.Request) {
	cur, err := decodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	posts, next, err := s.Store.ListPosts(r.Context(), cur, limit)
	if err != nil {
		s.logger("api").Error("list posts", "err", err)
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.postViews(r, posts), "nextCursor": encodeCursor(next)})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) handleGetPost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	p, err := s.Store.GetPost(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, s.postViews(r, []*store.Post{p})[0])
}

type postInput struct {
	Body     string   `json:"body"`
	Format   string   `json:"format"`
	AssetIDs []string `json:"assetIds"`
}

// validate checks the input; assets must currently be available, except ones
// listed in keep (already in the post being edited, possibly invalid now).
func (s *Server) validate(r *http.Request, in postInput, keep map[string]bool) (store.PostInput, int, string) {
	out := store.PostInput{Body: strings.TrimSpace(in.Body), Format: store.Format(in.Format), AssetIDs: in.AssetIDs}
	if out.Format == "" {
		out.Format = store.FormatMarkdown
	}
	if !out.Format.Valid() {
		return out, http.StatusBadRequest, "format must be markdown or plain"
	}
	if utf8.RuneCountInString(out.Body) > MaxBodyRunes {
		return out, http.StatusBadRequest, fmt.Sprintf("text longer than %d characters", MaxBodyRunes)
	}
	if out.AssetIDs == nil {
		out.AssetIDs = []string{}
	}
	if out.Body == "" && len(out.AssetIDs) == 0 {
		return out, http.StatusBadRequest, "a post needs text or media"
	}
	if len(out.AssetIDs) > MaxAssetsPerPost {
		return out, http.StatusBadRequest, fmt.Sprintf("at most %d media per post", MaxAssetsPerPost)
	}
	seen := map[string]bool{}
	var check []string
	for i, ref := range out.AssetIDs {
		name, id, valid := backend.SplitRef(ref)
		if !valid {
			return out, http.StatusBadRequest, "invalid asset id " + strconv.Quote(ref)
		}
		id = backend.Ref(name, id)
		out.AssetIDs[i] = id
		if seen[id] {
			return out, http.StatusBadRequest, "asset listed twice: " + id
		}
		seen[id] = true
		if !keep[id] {
			check = append(check, id)
		}
	}
	res := s.checkAssets(r, check)
	for _, id := range check {
		switch st := res[id].Status; {
		case st == backend.Unavailable:
			return out, http.StatusBadGateway, "cannot verify asset " + id + " with its media source"
		case st != backend.OK:
			return out, http.StatusUnprocessableEntity, "asset " + id + " is not available (" + string(st) + ")"
		}
	}
	return out, 0, ""
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	var in postInput
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "bad JSON: "+err.Error())
		return
	}
	pi, code, msg := s.validate(r, in, nil)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	p, err := s.Store.CreatePost(r.Context(), pi)
	if err != nil {
		s.logger("api").Error("create post", "err", err)
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusCreated, s.postViews(r, []*store.Post{p})[0])
}

func (s *Server) handleUpdatePost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	old, err := s.Store.GetPost(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	var in postInput
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "bad JSON: "+err.Error())
		return
	}
	keep := map[string]bool{}
	for _, a := range old.AssetIDs {
		keep[a] = true
	}
	pi, code, msg := s.validate(r, in, keep)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	p, err := s.Store.UpdatePost(r.Context(), id, pi)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.logger("api").Error("update post", "err", err)
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, s.postViews(r, []*store.Post{p})[0])
}

func (s *Server) handleDeletePost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err := s.Store.DeletePost(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) logger(module string) *slog.Logger { return logx.Module(s.Log, module) }
