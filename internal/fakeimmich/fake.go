// Package fakeimmich is an in-memory stand-in for the Immich server,
// implementing the subset of the v3.x REST API (per the published OpenAPI
// spec, see testdata) that immich-social-view uses. It is used by the
// integration tests and by cmd/fake-immich for local UI development.
package fakeimmich

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Tag struct {
	ID, Name, Value, ParentID string
	CreatedAt                 time.Time
}

type Asset struct {
	ID        string
	Type      string // IMAGE or VIDEO
	FileName  string
	MimeType  string
	CreatedAt time.Time
	Width     int
	Height    int
	Trashed   bool
	TagIDs    map[string]bool
	Original  []byte
	Thumb     []byte
	Preview   []byte
	Video     []byte // playback stream (VIDEO only)
}

type Server struct {
	APIKey string

	mu       sync.Mutex
	tags     map[string]*Tag
	assets   map[string]*Asset
	Requests []string // "METHOD /path" log, for assertions
}

func New(apiKey string) *Server {
	return &Server{APIKey: apiKey, tags: map[string]*Tag{}, assets: map[string]*Asset{}}
}

func NewUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// AddTag creates a tag; value is the full path ("a/b"), parent resolved by
// prefix if it exists.
func (s *Server) AddTag(value string) *Tag {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &Tag{ID: NewUUID(), Value: value, Name: value[strings.LastIndex(value, "/")+1:], CreatedAt: time.Now().UTC()}
	if i := strings.LastIndex(value, "/"); i > 0 {
		for _, p := range s.tags {
			if p.Value == value[:i] {
				t.ParentID = p.ID
			}
		}
	}
	s.tags[t.ID] = t
	return t
}

// AddImage creates an image asset with generated JPEG content.
func (s *Server) AddImage(name string, created time.Time, c color.RGBA, tagIDs ...string) *Asset {
	a := &Asset{ID: NewUUID(), Type: "IMAGE", FileName: name, MimeType: "image/jpeg", CreatedAt: created.UTC(),
		Width: 1200, Height: 800, TagIDs: map[string]bool{}}
	a.Original = solidJPEG(1200, 800, c)
	a.Preview = solidJPEG(600, 400, c)
	a.Thumb = solidJPEG(250, 166, c)
	for _, t := range tagIDs {
		a.TagIDs[t] = true
	}
	s.mu.Lock()
	s.assets[a.ID] = a
	s.mu.Unlock()
	return a
}

// AddVideo creates a video asset with placeholder bytes as its stream.
func (s *Server) AddVideo(name string, created time.Time, tagIDs ...string) *Asset {
	a := s.AddImage(name, created, color.RGBA{40, 40, 40, 255}, tagIDs...)
	s.mu.Lock()
	defer s.mu.Unlock()
	a.Type, a.MimeType = "VIDEO", "video/mp4"
	a.Video = bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB, enough for range tests
	a.Original = a.Video
	return a
}

func (s *Server) SetTagged(assetID, tagID string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.assets[assetID]; a != nil {
		if on {
			a.TagIDs[tagID] = true
		} else {
			delete(a.TagIDs, tagID)
		}
	}
}

func (s *Server) SetTrashed(assetID string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.assets[assetID]; a != nil {
		a.Trashed = on
	}
}

func (s *Server) Delete(assetID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.assets, assetID)
}

func (s *Server) ResetRequests() {
	s.mu.Lock()
	s.Requests = nil
	s.mu.Unlock()
}

func (s *Server) RequestLog() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.Requests...)
}

func solidJPEG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// a simple diagonal gradient so images are distinguishable
			f := uint8((x + y) * 64 / (w + h))
			img.SetRGBA(x, y, color.RGBA{c.R + f, c.G + f, c.B + f, 255})
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70})
	return buf.Bytes()
}

// ---- HTTP ----

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.Requests = append(s.Requests, r.Method+" "+r.URL.Path)
	key := s.APIKey
	s.mu.Unlock()
	if r.URL.Path != "/api/server/ping" && r.Header.Get("x-api-key") != key {
		jsonErr(w, http.StatusUnauthorized, "Invalid API key")
		return
	}
	s.mux().ServeHTTP(w, r)
}

func (s *Server) mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/server/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"res": "pong"})
	})
	m.HandleFunc("GET /api/tags", s.listTags)
	m.HandleFunc("GET /api/tags/{id}", s.getTag)
	m.HandleFunc("GET /api/assets/{id}", s.getAsset)
	m.HandleFunc("POST /api/search/metadata", s.searchMetadata)
	m.HandleFunc("GET /api/assets/{id}/thumbnail", s.media("thumbnail"))
	m.HandleFunc("GET /api/assets/{id}/original", s.media("original"))
	m.HandleFunc("GET /api/assets/{id}/video/playback", s.media("video"))
	return m
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// jsonErr mirrors Immich's error body shape.
func jsonErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"message": msg, "error": http.StatusText(code), "statusCode": code, "correlationId": "fake"})
}

func (s *Server) tagJSON(t *Tag) map[string]any {
	m := map[string]any{
		"id": t.ID, "name": t.Name, "value": t.Value,
		"createdAt": t.CreatedAt.Format(time.RFC3339Nano), "updatedAt": t.CreatedAt.Format(time.RFC3339Nano),
	}
	if t.ParentID != "" {
		m["parentId"] = t.ParentID
	}
	return m
}

func (s *Server) listTags(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]any{}
	for _, t := range s.tags {
		out = append(out, s.tagJSON(t))
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["value"].(string) < out[j]["value"].(string) })
	writeJSON(w, 200, out)
}

func (s *Server) getTag(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tags[r.PathValue("id")]
	if t == nil {
		jsonErr(w, 400, "Tag not found")
		return
	}
	writeJSON(w, 200, s.tagJSON(t))
}

// assetJSON renders an AssetResponseDto with all required fields.
func (s *Server) assetJSON(a *Asset, withTags bool) map[string]any {
	ts := a.CreatedAt.Format(time.RFC3339Nano)
	m := map[string]any{
		"id": a.ID, "type": a.Type, "originalFileName": a.FileName, "originalMimeType": a.MimeType,
		"originalPath": "/upload/" + a.FileName, "ownerId": "00000000-0000-4000-8000-000000000001",
		"checksum":  base64.StdEncoding.EncodeToString([]byte(a.ID[:20])),
		"createdAt": ts, "updatedAt": ts, "fileCreatedAt": ts, "fileModifiedAt": ts, "localDateTime": ts,
		"duration": nil, "thumbhash": nil, "width": a.Width, "height": a.Height,
		"hasMetadata": true, "isArchived": false, "isEdited": false, "isFavorite": false,
		"isOffline": false, "isTrashed": a.Trashed, "visibility": "timeline",
	}
	if a.Type == "VIDEO" {
		m["duration"] = 3000
	}
	if withTags {
		tags := []map[string]any{}
		for id := range a.TagIDs {
			if t := s.tags[id]; t != nil {
				tags = append(tags, s.tagJSON(t))
			}
		}
		m["tags"] = tags
	}
	return m
}

func (s *Server) getAsset(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.assets[r.PathValue("id")]
	if a == nil {
		jsonErr(w, 400, "Not found or no asset.read access")
		return
	}
	writeJSON(w, 200, s.assetJSON(a, true))
}

// hasTagOrDescendant mirrors Immich, where a tag filter matches child tags.
func (s *Server) hasTagOrDescendant(a *Asset, tagID string) bool {
	root := s.tags[tagID]
	for id := range a.TagIDs {
		if id == tagID {
			return true
		}
		if t := s.tags[id]; t != nil && root != nil && strings.HasPrefix(t.Value, root.Value+"/") {
			return true
		}
	}
	return false
}

func (s *Server) searchMetadata(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Filter *struct {
			TagIDs *struct {
				Any []string `json:"any"`
				All []string `json:"all"`
			} `json:"tagIds"`
		} `json:"filter"`
		TagIDs  []string `json:"tagIds"` // deprecated form
		Size    int      `json:"size"`
		Cursor  string   `json:"cursor"`
		OrderBy *struct {
			Direction string `json:"direction"`
		} `json:"orderBy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	var anyOf, all []string
	if req.Filter != nil && req.Filter.TagIDs != nil {
		anyOf, all = req.Filter.TagIDs.Any, req.Filter.TagIDs.All
	}
	all = append(all, req.TagIDs...)
	if req.Size <= 0 {
		req.Size = 250
	}
	offset := 0
	if req.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(req.Cursor)
		if err == nil {
			offset, err = strconv.Atoi(string(b))
		}
		if err != nil || offset < 0 {
			jsonErr(w, 400, "invalid cursor")
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	var hits []*Asset
	for _, a := range s.assets {
		if a.Trashed {
			continue
		}
		ok := true
		for _, t := range all {
			ok = ok && s.hasTagOrDescendant(a, t)
		}
		if len(anyOf) > 0 {
			found := false
			for _, t := range anyOf {
				found = found || s.hasTagOrDescendant(a, t)
			}
			ok = ok && found
		}
		if ok {
			hits = append(hits, a)
		}
	}
	asc := req.OrderBy != nil && req.OrderBy.Direction == "asc"
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].CreatedAt.Equal(hits[j].CreatedAt) {
			return hits[i].ID < hits[j].ID
		}
		return hits[i].CreatedAt.After(hits[j].CreatedAt) != asc
	})
	total := len(hits)
	if offset > len(hits) {
		offset = len(hits)
	}
	hits = hits[offset:]
	var next any
	if len(hits) > req.Size {
		hits = hits[:req.Size]
		next = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + req.Size)))
	}
	items := make([]map[string]any, 0, len(hits))
	for _, a := range hits {
		items = append(items, s.assetJSON(a, false))
	}
	writeJSON(w, 200, map[string]any{
		"albums": map[string]any{"total": 0, "count": 0, "items": []any{}, "facets": []any{}, "nextPage": nil},
		"assets": map[string]any{"total": total, "count": len(items), "items": items, "facets": []any{},
			"nextCursor": next, "nextPage": nil},
	})
}

func (s *Server) media(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		a := s.assets[r.PathValue("id")]
		s.mu.Unlock()
		if a == nil {
			jsonErr(w, 400, "Not found or no asset.read access")
			return
		}
		var data []byte
		ctype := "image/jpeg"
		switch kind {
		case "thumbnail":
			switch r.URL.Query().Get("size") {
			case "", "thumbnail":
				data = a.Thumb
			case "preview", "fullsize":
				data = a.Preview
			default:
				jsonErr(w, 400, "invalid size")
				return
			}
		case "original":
			data, ctype = a.Original, a.MimeType
		case "video":
			if a.Type != "VIDEO" {
				jsonErr(w, 400, "Asset is not a video")
				return
			}
			data, ctype = a.Video, "video/mp4"
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Cache-Control", "private, max-age=86400, no-transform")
		// ServeContent implements Range, If-None-Match etc. like Immich's
		// sendFile does for these endpoints.
		w.Header().Set("ETag", `"`+a.ID[:8]+kind+`"`)
		http.ServeContent(w, r, "", a.CreatedAt, bytes.NewReader(data))
	}
}

// SetAPIKey changes the accepted key (simulates a revoked key).
func (s *Server) SetAPIKey(k string) {
	s.mu.Lock()
	s.APIKey = k
	s.mu.Unlock()
}

// DeleteTag removes a tag and its assignments.
func (s *Server) DeleteTag(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tags, id)
	for _, a := range s.assets {
		delete(a.TagIDs, id)
	}
}
