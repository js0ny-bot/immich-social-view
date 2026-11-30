// Package server wires the HTTP API, the Immich media proxy and the
// embedded frontend.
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

	"immich-social-view/internal/immich"
	"immich-social-view/internal/logx"
	"immich-social-view/internal/scope"
	"immich-social-view/internal/store"
)

const (
	MaxBodyRunes     = 10000
	MaxAssetsPerPost = 50
)

type Server struct {
	Store  *store.Store
	Immich *immich.Client
	Scope  *scope.Checker
	Auth   *Auth
	Static fs.FS // built frontend (index.html at root); may be nil
	Log    *slog.Logger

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
	api.HandleFunc("GET /api/tag-assets", s.handleTagAssets)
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

type AssetView struct {
	ID       string       `json:"id"`
	Status   scope.Status `json:"status"`
	Type     string       `json:"type,omitempty"`
	Width    *int         `json:"width,omitempty"`
	Height   *int         `json:"height,omitempty"`
	Duration *int         `json:"durationMs,omitempty"`
	TakenAt  string       `json:"takenAt,omitempty"`
	FileName string       `json:"fileName,omitempty"`
}

func assetView(id string, r scope.Result) AssetView {
	v := AssetView{ID: id, Status: r.Status}
	// Only describe assets that may be shown; invalid ones stay opaque.
	if r.Status == scope.OK && r.Asset != nil {
		a := r.Asset
		v.Type, v.Width, v.Height, v.Duration = a.Type, a.Width, a.Height, a.Duration
		v.TakenAt, v.FileName = a.LocalDateTime, a.OriginalFileName
	}
	return v
}

type PostView struct {
	ID        int64       `json:"id"`
	Body      string      `json:"body"`
	Format    string      `json:"format"`
	HTML      string      `json:"html"`
	Assets    []AssetView `json:"assets"`
	CreatedAt time.Time   `json:"createdAt"`
	UpdatedAt time.Time   `json:"updatedAt"`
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
	res := s.Scope.CheckMany(r.Context(), ids)
	out := make([]PostView, 0, len(posts))
	for _, p := range posts {
		v := PostView{ID: p.ID, Body: p.Body, Format: string(p.Format), HTML: s.render(p),
			CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, Assets: make([]AssetView, 0, len(p.AssetIDs))}
		for _, id := range p.AssetIDs {
			v.Assets = append(v.Assets, assetView(id, res[id]))
		}
		out = append(out, v)
	}
	return out
}

// ---- API ----

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	t, err := s.Scope.Tag(r.Context())
	if err != nil {
		s.logger("api").Error("resolve tag", "err", err)
		writeError(w, http.StatusBadGateway, "cannot reach Immich or resolve tag")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tag":    map[string]string{"id": t.ID, "name": t.Name, "value": t.Value},
		"limits": map[string]int{"bodyChars": MaxBodyRunes, "assetsPerPost": MaxAssetsPerPost},
	})
}

func (s *Server) handleTagAssets(w http.ResponseWriter, r *http.Request) {
	t, err := s.Scope.Tag(r.Context())
	if err != nil {
		s.logger("api").Error("resolve tag", "err", err)
		writeError(w, http.StatusBadGateway, "cannot reach Immich or resolve tag")
		return
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if size <= 0 || size > 500 {
		size = 100
	}
	page, err := s.Immich.AssetsByTag(r.Context(), t.ID, r.URL.Query().Get("cursor"), size)
	if err != nil {
		s.logger("api").Error("search tag assets", "err", err)
		writeError(w, http.StatusBadGateway, "Immich search failed")
		return
	}
	s.Scope.Remember(page.Items)
	items := make([]AssetView, 0, len(page.Items))
	for i := range page.Items {
		a := &page.Items[i]
		if a.IsTrashed {
			continue
		}
		items = append(items, assetView(a.ID, scope.Result{Status: scope.OK, Asset: a}))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextCursor": page.NextCursor})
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

// validate checks the input; assets must currently be in scope, except ones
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
	for _, id := range out.AssetIDs {
		id = strings.ToLower(id)
		if !immich.IsUUID(id) {
			return out, http.StatusBadRequest, "invalid asset id " + strconv.Quote(id)
		}
		if seen[id] {
			return out, http.StatusBadRequest, "asset listed twice: " + id
		}
		seen[id] = true
		if !keep[id] {
			check = append(check, id)
		}
	}
	for i := range out.AssetIDs {
		out.AssetIDs[i] = strings.ToLower(out.AssetIDs[i])
	}
	res := s.Scope.CheckMany(r.Context(), check)
	for _, id := range check {
		switch st := res[id].Status; {
		case st == scope.Unavailable:
			return out, http.StatusBadGateway, "cannot verify asset " + id + " with Immich"
		case !st.Valid():
			return out, http.StatusUnprocessableEntity, "asset " + id + " is not in the tag (" + string(st) + ")"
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
