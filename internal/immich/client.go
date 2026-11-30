// Package immich is a minimal client for the parts of the Immich REST API
// (v3.x OpenAPI) this app needs. Authentication uses the x-api-key header.
package immich

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ErrNotFound is returned when Immich reports an asset/tag as missing.
// Immich answers 400 ("Not found or no asset.read access") for unknown ids
// in many endpoints, and 404 in others; both map here.
var ErrNotFound = errors.New("immich: not found")

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// IsUUID reports whether s looks like an Immich id.
func IsUUID(s string) bool { return uuidRE.MatchString(s) }

type Client struct {
	base   string // ends with /api
	apiKey string
	http   *http.Client
}

func New(baseURL, apiKey string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 0} // media streams can be long; callers use contexts
	}
	b := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(b, "/api") {
		b += "/api"
	}
	return &Client{base: b, apiKey: apiKey, http: hc}
}

type Tag struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	ParentID string `json:"parentId,omitempty"`
}

type Asset struct {
	ID               string  `json:"id"`
	Type             string  `json:"type"` // IMAGE, VIDEO, AUDIO, OTHER
	OriginalFileName string  `json:"originalFileName"`
	OriginalMimeType string  `json:"originalMimeType,omitempty"`
	FileCreatedAt    string  `json:"fileCreatedAt"`
	LocalDateTime    string  `json:"localDateTime"`
	IsTrashed        bool    `json:"isTrashed"`
	Visibility       string  `json:"visibility"`
	Width            *int    `json:"width"`
	Height           *int    `json:"height"`
	Duration         *int    `json:"duration"` // ms (v3); may be absent
	Thumbhash        *string `json:"thumbhash"`
	Tags             []Tag   `json:"tags,omitempty"`
}

// HasTag reports whether the asset carries tag t or one of its descendants.
func (a *Asset) HasTag(t *Tag) bool {
	for _, x := range a.Tags {
		if x.ID == t.ID || (t.Value != "" && strings.HasPrefix(x.Value, t.Value+"/")) {
			return true
		}
	}
	return false
}

type StatusError struct {
	Method, Path string
	Code         int
	Body         string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("immich %s %s: HTTP %d: %s", e.Method, e.Path, e.Code, e.Body)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.http.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		se := &StatusError{Method: method, Path: path, Code: resp.StatusCode, Body: string(b)}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest {
			return errors.Join(ErrNotFound, se)
		}
		return se
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) Ping(ctx context.Context) error {
	var r struct {
		Res string `json:"res"`
	}
	if err := c.do(ctx, http.MethodGet, "/server/ping", nil, &r); err != nil {
		return err
	}
	if r.Res != "pong" {
		return fmt.Errorf("immich ping: unexpected answer %q", r.Res)
	}
	return nil
}

func (c *Client) Tags(ctx context.Context) ([]Tag, error) {
	var tags []Tag
	return tags, c.do(ctx, http.MethodGet, "/tags", nil, &tags)
}

func (c *Client) Tag(ctx context.Context, id string) (*Tag, error) {
	var t Tag
	return &t, c.do(ctx, http.MethodGet, "/tags/"+url.PathEscape(id), nil, &t)
}

// ResolveTag finds a tag by UUID, full value path or unique leaf name.
func (c *Client) ResolveTag(ctx context.Context, ref string) (*Tag, error) {
	ref = strings.TrimSpace(ref)
	if IsUUID(ref) {
		return c.Tag(ctx, ref)
	}
	tags, err := c.Tags(ctx)
	if err != nil {
		return nil, err
	}
	var byName []Tag
	for _, t := range tags {
		if t.Value == ref {
			return &t, nil
		}
		if t.Name == ref {
			byName = append(byName, t)
		}
	}
	switch len(byName) {
	case 1:
		return &byName[0], nil
	case 0:
		return nil, fmt.Errorf("tag %q not found in Immich", ref)
	default:
		vals := make([]string, len(byName))
		for i, t := range byName {
			vals[i] = t.Value
		}
		return nil, fmt.Errorf("tag name %q is ambiguous (%s); use the full path or id", ref, strings.Join(vals, ", "))
	}
}

// Asset fetches one asset. Missing assets yield ErrNotFound.
func (c *Client) Asset(ctx context.Context, id string) (*Asset, error) {
	if !IsUUID(id) {
		return nil, ErrNotFound
	}
	var a Asset
	if err := c.do(ctx, http.MethodGet, "/assets/"+id, nil, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// SearchPage is one page of POST /search/metadata.
type SearchPage struct {
	Items      []Asset
	NextCursor string
}

// AssetsByTag lists assets carrying the tag (Immich includes descendant
// tags), newest first, using the v3.2+ filter/cursor API.
func (c *Client) AssetsByTag(ctx context.Context, tagID, cursor string, size int) (*SearchPage, error) {
	if size <= 0 || size > 1000 {
		size = 100
	}
	req := map[string]any{
		"filter": map[string]any{
			"tagIds": map[string]any{"any": []string{tagID}},
		},
		"orderBy": map[string]any{"field": "fileCreatedAt", "direction": "desc"},
		"size":    size,
	}
	if cursor != "" {
		req["cursor"] = cursor
	}
	var resp struct {
		Assets struct {
			Items      []Asset `json:"items"`
			NextCursor *string `json:"nextCursor"`
		} `json:"assets"`
	}
	if err := c.do(ctx, http.MethodPost, "/search/metadata", req, &resp); err != nil {
		return nil, err
	}
	p := &SearchPage{Items: resp.Assets.Items}
	if resp.Assets.NextCursor != nil {
		p.NextCursor = *resp.Assets.NextCursor
	}
	return p, nil
}

// MediaKind selects which binary endpoint to stream.
type MediaKind int

const (
	MediaThumbnail MediaKind = iota // size=thumbnail (small webp)
	MediaPreview                    // size=preview (large jpeg)
	MediaOriginal
	MediaVideo // transcoded playback stream
)

// passRequestHeaders are forwarded from the browser to Immich.
var passRequestHeaders = []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"}

// OpenMedia starts a streaming request for an asset's binary. The caller
// must close the response body. The response is returned for any status so
// that 206/304/416 can be passed through.
func (c *Client) OpenMedia(ctx context.Context, id string, kind MediaKind, in http.Header) (*http.Response, error) {
	if !IsUUID(id) {
		return nil, ErrNotFound
	}
	var p string
	switch kind {
	case MediaThumbnail:
		p = "/assets/" + id + "/thumbnail?size=thumbnail"
	case MediaPreview:
		p = "/assets/" + id + "/thumbnail?size=preview"
	case MediaOriginal:
		p = "/assets/" + id + "/original"
	case MediaVideo:
		p = "/assets/" + id + "/video/playback"
	default:
		return nil, fmt.Errorf("unknown media kind %d", kind)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+p, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", c.apiKey)
	for _, h := range passRequestHeaders {
		if v := in.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	return c.http.Do(req)
}
