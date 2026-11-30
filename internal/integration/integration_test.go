// Package integration runs the whole HTTP application against the fake
// Immich server (which checks all traffic against the Immich OpenAPI spec).
package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"immich-social-view/internal/backend"
	"immich-social-view/internal/fakeimmich"
	"immich-social-view/internal/immich"
	"immich-social-view/internal/logx"
	"immich-social-view/internal/server"
	"immich-social-view/internal/store"
)

type env struct {
	t      *testing.T
	fake   *fakeimmich.Server
	app    *httptest.Server
	client *http.Client
	tag    *fakeimmich.Tag
	logs   *bytes.Buffer
	store  *store.Store
}

// newEnv starts fake Immich + the app. ttl is the scope cache TTL.
func newEnv(t *testing.T, ttl time.Duration) *env {
	t.Helper()
	return newEnvWithLocal(t, ttl, nil)
}

func newEnvWithLocal(t *testing.T, ttl time.Duration, local *backend.Local) *env {
	t.Helper()
	f := fakeimmich.New("test-key")
	tag := f.AddTag("social")
	conf, err := fakeimmich.NewConformance(f)
	if err != nil {
		t.Fatal(err)
	}
	im := httptest.NewServer(conf)
	t.Cleanup(func() {
		im.Close()
		if v := conf.Violations(); len(v) > 0 {
			t.Errorf("Immich OpenAPI violations:\n%s", strings.Join(v, "\n"))
		}
	})

	st, err := store.Open(filepath.Join(t.TempDir(), "isv.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	keyHex, _ := st.MetaGetOrInit(context.Background(), "session_key", server.NewSessionKey)
	key, _ := hex.DecodeString(keyHex)
	hash, _ := server.HashPassword("correct horse")

	ic := immich.New(im.URL, "test-key", nil)
	logs := &bytes.Buffer{}
	srv := &server.Server{
		Store:         st,
		Sources:       map[string]backend.Source{backend.ImmichName: backend.NewImmich(ic, "social", ttl)},
		DefaultSource: backend.ImmichName,
		Auth:          server.NewAuth("", hash, key, time.Hour, false),
		Static:        fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>isv</title>")}},
		Log:           logx.New(logs, slog.LevelDebug),
	}
	if local != nil {
		srv.Sources[backend.LocalName] = local
		srv.DefaultSource = backend.LocalName
	}
	app := httptest.NewServer(srv.Handler())
	t.Cleanup(app.Close)
	jar, _ := cookiejar.New(nil)
	return &env{t: t, fake: f, app: app, client: &http.Client{Jar: jar}, tag: tag, logs: logs, store: st}
}

func (e *env) do(method, path string, body any, hdr ...string) (*http.Response, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.app.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("X-ISV", "1")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func (e *env) want(code int, method, path string, body any, hdr ...string) []byte {
	e.t.Helper()
	res, b := e.do(method, path, body, hdr...)
	if res.StatusCode != code {
		e.t.Fatalf("%s %s: status %d, want %d: %s", method, path, res.StatusCode, code, b)
	}
	return b
}

func (e *env) login() {
	e.t.Helper()
	e.want(200, "POST", "/api/login", map[string]string{"password": "correct horse"})
}

type assetView struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Type   string `json:"type"`
}

type postView struct {
	ID     int64       `json:"id"`
	Body   string      `json:"body"`
	HTML   string      `json:"html"`
	Assets []assetView `json:"assets"`
}

func decode[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return v
}

func TestAuthRequired(t *testing.T) {
	e := newEnv(t, time.Minute)
	a := e.fake.AddImage("a.jpg", time.Now(), color.RGBA{255, 0, 0, 255}, e.tag.ID)
	for _, p := range []string{"/api/posts", "/api/tag-assets", "/api/config", "/media/" + a.ID + "/thumbnail"} {
		e.want(401, "GET", p, nil)
	}
	e.want(401, "POST", "/api/login", map[string]string{"password": "wrong"})
	// login without the anti-CSRF header is refused
	req, _ := http.NewRequest("POST", e.app.URL+"/api/login", strings.NewReader(`{"password":"correct horse"}`))
	if res, _ := e.client.Do(req); res.StatusCode != 403 {
		t.Fatalf("login without X-ISV: %d", res.StatusCode)
	}
	e.login()
	if s := decode[map[string]bool](t, e.want(200, "GET", "/api/session", nil)); !s["authenticated"] {
		t.Fatal("session not authenticated after login")
	}
	e.want(200, "GET", "/api/posts", nil)
	// state-changing request without header is refused even when logged in
	req, _ = http.NewRequest("POST", e.app.URL+"/api/posts", strings.NewReader(`{"body":"x"}`))
	if res, _ := e.client.Do(req); res.StatusCode != 403 {
		t.Fatalf("POST without X-ISV: %d", res.StatusCode)
	}
	e.want(200, "POST", "/api/logout", nil)
	e.want(401, "GET", "/api/posts", nil)
	// the SPA itself is public (it only shows a login form)
	if b := e.want(200, "GET", "/some/route", nil); !bytes.Contains(b, []byte("<title>isv")) {
		t.Fatalf("SPA fallback: %s", b)
	}
	if !strings.Contains(e.logs.String(), "[WARN] auth.login failed login") {
		t.Fatalf("failed login not logged:\n%s", e.logs)
	}
}

func TestPostLifecycleAndInvalidation(t *testing.T) {
	e := newEnv(t, 0) // no cache: Immich changes are visible immediately
	e.login()
	now := time.Now()
	child := e.fake.AddTag("social/trips")
	other := e.fake.AddTag("private")
	a1 := e.fake.AddImage("1.jpg", now, color.RGBA{200, 0, 0, 255}, e.tag.ID)
	a2 := e.fake.AddImage("2.jpg", now.Add(-time.Hour), color.RGBA{0, 200, 0, 255}, child.ID)
	a3 := e.fake.AddImage("3.jpg", now.Add(-2*time.Hour), color.RGBA{0, 0, 200, 255}, e.tag.ID)
	vid := e.fake.AddVideo("v.mp4", now.Add(-3*time.Hour), e.tag.ID)
	priv := e.fake.AddImage("secret.jpg", now, color.RGBA{}, other.ID)

	cfg := decode[map[string]any](t, e.want(200, "GET", "/api/config", nil))
	if cfg["tag"].(map[string]any)["id"] != e.tag.ID {
		t.Fatalf("config: %v", cfg)
	}

	// Picker lists tag (incl. child tag) assets, newest first, paginated.
	type page struct {
		Items      []assetView `json:"items"`
		NextCursor string      `json:"nextCursor"`
	}
	p1 := decode[page](t, e.want(200, "GET", "/api/tag-assets?size=3", nil))
	p2 := decode[page](t, e.want(200, "GET", "/api/tag-assets?size=3&cursor="+p1.NextCursor, nil))
	ids := []string{}
	for _, a := range append(p1.Items, p2.Items...) {
		ids = append(ids, a.ID)
	}
	if got, want := strings.Join(ids, ","), strings.Join([]string{a1.ID, a2.ID, a3.ID, vid.ID}, ","); got != want || p2.NextCursor != "" {
		t.Fatalf("tag assets %s (next %q), want %s", got, p2.NextCursor, want)
	}

	// Out-of-scope assets cannot be posted.
	b := e.want(422, "POST", "/api/posts", map[string]any{"body": "x", "assetIds": []string{priv.ID}})
	if !strings.Contains(string(b), "untagged") {
		t.Fatalf("%s", b)
	}
	e.want(422, "POST", "/api/posts", map[string]any{"body": "x", "assetIds": []string{fakeimmich.NewUUID()}})
	e.want(400, "POST", "/api/posts", map[string]any{"body": "x", "assetIds": []string{a1.ID, a1.ID}})
	e.want(400, "POST", "/api/posts", map[string]any{"body": "", "assetIds": []string{}})
	e.want(400, "POST", "/api/posts", map[string]any{"body": "x", "format": "html"})
	e.want(400, "POST", "/api/posts", map[string]any{"body": "x", "extra": 1})

	// Create a post; order is the caller's, markdown is rendered safely.
	body := "**hello** <script>alert(1)</script> [x](javascript:alert(1))"
	post := decode[postView](t, e.want(201, "POST", "/api/posts",
		map[string]any{"body": body, "format": "markdown", "assetIds": []string{a3.ID, vid.ID, a1.ID, strings.ToUpper(a2.ID)}}))
	if len(post.Assets) != 4 || post.Assets[0].ID != a3.ID || post.Assets[3].ID != a2.ID || post.Assets[1].Type != "VIDEO" {
		t.Fatalf("post assets: %+v", post.Assets)
	}
	if !strings.Contains(post.HTML, "<strong>hello</strong>") || strings.Contains(post.HTML, "<script>") || strings.Contains(post.HTML, "javascript:") {
		t.Fatalf("unsafe or wrong HTML: %s", post.HTML)
	}
	text := decode[postView](t, e.want(201, "POST", "/api/posts", map[string]any{"body": "<b>plain</b>\nline", "format": "plain"}))
	if text.HTML != "<p>&lt;b&gt;plain&lt;/b&gt;<br>line</p>" {
		t.Fatalf("plain HTML: %s", text.HTML)
	}

	// Media proxy: in scope works, incl. Range for video; out of scope 404s.
	res, img := e.do("GET", "/media/"+a1.ID+"/thumbnail", nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" || len(img) == 0 {
		t.Fatalf("thumbnail: %d %s", res.StatusCode, res.Header)
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") || res.Header.Get("Cache-Control") != "private, max-age=300" {
		t.Fatalf("media headers: %v", res.Header)
	}
	e.want(200, "GET", "/media/"+a1.ID+"/preview", nil)
	e.want(200, "GET", "/media/"+a1.ID+"/original", nil)
	res, chunk := e.do("GET", "/media/"+vid.ID+"/video", nil, "Range", "bytes=0-9")
	if res.StatusCode != 206 || string(chunk) != "0123456789" || res.Header.Get("Content-Range") != "bytes 0-9/65536" {
		t.Fatalf("video range: %d %q %v", res.StatusCode, chunk, res.Header)
	}
	e.want(404, "GET", "/media/"+a1.ID+"/video", nil) // not a video
	e.want(404, "GET", "/media/"+priv.ID+"/thumbnail", nil)
	e.want(404, "GET", "/media/"+priv.ID+"/original", nil)
	e.want(404, "GET", "/media/"+fakeimmich.NewUUID()+"/thumbnail", nil)
	e.want(404, "GET", "/media/..%2fserver%2fping/thumbnail", nil)
	e.want(404, "GET", "/media/"+a1.ID+"/bogus", nil)
	e.fake.ResetRequests()
	e.want(404, "GET", "/media/"+priv.ID+"/original", nil)
	for _, r := range e.fake.RequestLog() {
		if strings.Contains(r, "/original") || strings.Contains(r, "/thumbnail") {
			t.Fatalf("out-of-scope binary was requested from Immich: %v", e.fake.RequestLog())
		}
	}

	// Invalidate: untag a3, trash vid, delete a1. Records stay, shown invalid.
	e.fake.SetTagged(a3.ID, e.tag.ID, false)
	e.fake.SetTrashed(vid.ID, true)
	e.fake.Delete(a1.ID)
	got := decode[postView](t, e.want(200, "GET", fmt.Sprintf("/api/posts/%d", post.ID), nil))
	statuses := []string{}
	for _, a := range got.Assets {
		statuses = append(statuses, a.Status)
		if a.Status != "ok" && a.Type != "" {
			t.Fatalf("invalid asset leaks metadata: %+v", a)
		}
	}
	if s := strings.Join(statuses, ","); s != "untagged,trashed,missing,ok" {
		t.Fatalf("statuses %s", s)
	}
	for _, id := range []string{a3.ID, vid.ID, a1.ID} {
		e.want(404, "GET", "/media/"+id+"/thumbnail", nil)
	}
	e.want(200, "GET", "/media/"+a2.ID+"/thumbnail", nil)

	// Editing text keeps the invalid assets (they are already in the post),
	// but adding a new out-of-scope one is refused.
	upd := decode[postView](t, e.want(200, "PUT", fmt.Sprintf("/api/posts/%d", post.ID),
		map[string]any{"body": "edited", "format": "plain", "assetIds": []string{a2.ID, a3.ID, vid.ID, a1.ID}}))
	if upd.Body != "edited" || len(upd.Assets) != 4 || upd.Assets[0].ID != a2.ID {
		t.Fatalf("update: %+v", upd)
	}
	e.want(422, "PUT", fmt.Sprintf("/api/posts/%d", post.ID), map[string]any{"body": "x", "assetIds": []string{priv.ID}})

	// Re-tagging brings the asset back.
	e.fake.SetTagged(a3.ID, e.tag.ID, true)
	got = decode[postView](t, e.want(200, "GET", fmt.Sprintf("/api/posts/%d", post.ID), nil))
	if got.Assets[1].Status != "ok" {
		t.Fatalf("re-tagged asset: %+v", got.Assets[1])
	}

	// Timeline: newest first.
	type tl struct {
		Items      []postView `json:"items"`
		NextCursor string     `json:"nextCursor"`
	}
	l := decode[tl](t, e.want(200, "GET", "/api/posts", nil))
	if len(l.Items) != 2 || l.Items[0].ID != text.ID || l.Items[1].ID != post.ID {
		t.Fatalf("timeline: %+v", l.Items)
	}
	l = decode[tl](t, e.want(200, "GET", "/api/posts?limit=1", nil))
	l2 := decode[tl](t, e.want(200, "GET", "/api/posts?limit=1&cursor="+l.NextCursor, nil))
	if len(l2.Items) != 1 || l2.Items[0].ID != post.ID || l2.NextCursor != "" {
		t.Fatalf("timeline page 2: %+v", l2)
	}
	e.want(400, "GET", "/api/posts?cursor=junk", nil)

	// Delete.
	e.want(204, "DELETE", fmt.Sprintf("/api/posts/%d", post.ID), nil)
	e.want(404, "GET", fmt.Sprintf("/api/posts/%d", post.ID), nil)
	e.want(404, "DELETE", fmt.Sprintf("/api/posts/%d", post.ID), nil)
}

func TestScopeCacheBoundsRevocationDelay(t *testing.T) {
	e := newEnv(t, time.Hour)
	e.login()
	a := e.fake.AddImage("a.jpg", time.Now(), color.RGBA{}, e.tag.ID)
	e.want(200, "GET", "/media/"+a.ID+"/thumbnail", nil)
	e.fake.SetTagged(a.ID, e.tag.ID, false)
	// Within the TTL the cached verdict stands...
	e.want(200, "GET", "/media/"+a.ID+"/thumbnail", nil)
	// ...but a deletion detected from upstream drops it at once.
	e.fake.Delete(a.ID)
	e.want(404, "GET", "/media/"+a.ID+"/thumbnail", nil)
}

func TestImmichDown(t *testing.T) {
	e := newEnv(t, 0)
	e.login()
	a := e.fake.AddImage("a.jpg", time.Now(), color.RGBA{}, e.tag.ID)
	p := decode[postView](t, e.want(201, "POST", "/api/posts", map[string]any{"body": "x", "assetIds": []string{a.ID}}))
	e.fake.SetAPIKey("rotated") // every Immich call now fails with 401
	got := decode[postView](t, e.want(200, "GET", fmt.Sprintf("/api/posts/%d", p.ID), nil))
	if got.Assets[0].Status != "unavailable" {
		t.Fatalf("status %s", got.Assets[0].Status)
	}
	e.want(502, "GET", "/media/"+a.ID+"/thumbnail", nil)
	e.want(502, "GET", "/api/tag-assets", nil)
	e.want(502, "POST", "/api/posts", map[string]any{"body": "x", "assetIds": []string{fakeimmich.NewUUID()}})
}

func TestLocalDefaultWithLegacyAttachments(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"a/photo.png": picture.Bytes(),
		"a.png":       picture.Bytes(),
		"clip.mp4":    []byte("video bytes"),
		".hidden.png": picture.Bytes(),
		"other.txt":   []byte("not media"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, picture.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "outside.png")); err != nil {
		t.Fatal(err)
	}
	local, err := backend.OpenLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	e := newEnvWithLocal(t, 0, local)
	oldAsset := e.fake.AddImage("legacy.jpg", time.Now(), color.RGBA{}, e.tag.ID)
	oldPost, err := e.store.CreatePost(context.Background(), store.PostInput{
		Body: "old post", Format: store.FormatPlain, AssetIDs: []string{oldAsset.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.want(401, "GET", "/api/assets", nil)
	e.login()
	cfg := decode[map[string]any](t, e.want(200, "GET", "/api/config", nil))
	if cfg["mediaSource"] != "local" || cfg["tag"] != nil {
		t.Fatalf("local config: %v", cfg)
	}

	type page struct {
		Items      []backend.Asset `json:"items"`
		NextCursor string          `json:"nextCursor"`
	}
	first := decode[page](t, e.want(200, "GET", "/api/assets?size=1", nil))
	second := decode[page](t, e.want(200, "GET", "/api/assets?size=2&cursor="+first.NextCursor, nil))
	if len(first.Items) != 1 || first.Items[0].FileName != "photo.png" || first.NextCursor == "" ||
		len(second.Items) != 2 || second.Items[0].FileName != "a.png" || !second.Items[1].WithoutThumbnail || second.NextCursor != "" {
		t.Fatalf("local pages: %+v %+v", first, second)
	}
	e.want(400, "GET", "/api/assets?cursor=%21", nil)
	legacy := decode[page](t, e.want(200, "GET", "/api/tag-assets", nil))
	if len(legacy.Items) != 1 || legacy.Items[0].ID != oldAsset.ID {
		t.Fatalf("legacy picker: %+v", legacy)
	}

	img, video := first.Items[0].ID, second.Items[1].ID
	imgURL := "/media/" + url.PathEscape(img) + "/"
	res, b := e.do("GET", imgURL+"thumbnail", nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || !bytes.Equal(b, picture.Bytes()) {
		t.Fatalf("local image: HTTP %d %v", res.StatusCode, res.Header)
	}
	if got := e.want(206, "GET", "/media/"+url.PathEscape(video)+"/video", nil, "Range", "bytes=0-4"); string(got) != "video" {
		t.Fatalf("video range: %q", got)
	}
	for _, name := range []string{"outside.png", "../outside.png", ".hidden.png", "other.txt"} {
		ref := url.PathEscape("local:" + base64.RawURLEncoding.EncodeToString([]byte(name)))
		e.want(404, "GET", "/media/"+ref+"/original", nil)
	}

	postURL := fmt.Sprintf("/api/posts/%d", oldPost.ID)
	got := decode[postView](t, e.want(200, "GET", postURL, nil))
	if got.Assets[0].ID != oldAsset.ID || got.Assets[0].Status != "ok" {
		t.Fatalf("legacy post: %+v", got)
	}
	e.want(200, "GET", "/media/"+oldAsset.ID+"/thumbnail", nil)
	input := map[string]any{"body": "mixed", "assetIds": []string{oldAsset.ID, img, video}}
	got = decode[postView](t, e.want(200, "PUT", postURL, input))
	if len(got.Assets) != 3 || got.Assets[1].ID != img || got.Assets[2].Type != "VIDEO" {
		t.Fatalf("mixed post: %+v", got)
	}

	if err := os.Remove(filepath.Join(dir, "a", "photo.png")); err != nil {
		t.Fatal(err)
	}
	e.fake.SetTagged(oldAsset.ID, e.tag.ID, false)
	e.want(404, "GET", imgURL+"original", nil)
	e.want(404, "GET", "/media/"+oldAsset.ID+"/thumbnail", nil)
	got = decode[postView](t, e.want(200, "PUT", postURL, input))
	if got.Assets[0].Status != "untagged" || got.Assets[1].Status != "missing" || got.Assets[2].Status != "ok" {
		t.Fatalf("invalidated attachments: %+v", got)
	}
}
