package fakeimmich

import (
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSpecLoads(t *testing.T) {
	doc, err := LoadSpec()
	if err != nil {
		t.Fatal(err)
	}
	if doc.Info.Version != strings.TrimPrefix(SpecVersion, "v") {
		t.Fatalf("spec version %s, want %s", doc.Info.Version, SpecVersion)
	}
	for _, p := range []string{"/tags", "/tags/{id}", "/assets/{id}", "/search/metadata",
		"/assets/{id}/thumbnail", "/assets/{id}/original", "/assets/{id}/video/playback", "/server/ping"} {
		if doc.Paths.Find(p) == nil {
			t.Errorf("spec lacks %s", p)
		}
	}
}

// The fake's responses must satisfy the real spec, and the validator must
// actually reject things that don't.
func TestFakeConformsToSpec(t *testing.T) {
	f := New("k")
	tag := f.AddTag("social")
	f.AddTag("social/sub")
	a := f.AddImage("a.jpg", time.Now(), color.RGBA{200, 0, 0, 255}, tag.ID)
	v := f.AddVideo("v.mp4", time.Now(), tag.ID)
	c, err := NewConformance(f)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c)
	defer srv.Close()
	do := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("x-api-key", "k")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res
	}
	do("GET", "/api/server/ping", "")
	do("GET", "/api/tags", "")
	do("GET", "/api/tags/"+tag.ID, "")
	do("GET", "/api/assets/"+a.ID, "")
	do("GET", "/api/assets/"+v.ID, "")
	do("POST", "/api/search/metadata", `{"filter":{"tagIds":{"any":["`+tag.ID+`"]}},"size":1,"orderBy":{"field":"fileCreatedAt","direction":"desc"}}`)
	do("GET", "/api/assets/"+a.ID+"/thumbnail?size=preview", "")
	if vs := c.Violations(); len(vs) != 0 {
		t.Fatalf("violations:\n%s", strings.Join(vs, "\n"))
	}
	// A request the spec forbids must be flagged.
	do("POST", "/api/search/metadata", `{"size":0,"bogus":1}`)
	do("GET", "/api/assets/"+a.ID+"/thumbnail?size=huge", "")
	if n := len(c.Violations()); n != 2 {
		t.Fatalf("want 2 violations for bad requests, got %d: %v", n, c.Violations())
	}
}

func TestFakeRangeAndPaging(t *testing.T) {
	f := New("k")
	tag := f.AddTag("t")
	v := f.AddVideo("v.mp4", time.Now(), tag.ID)
	for i := 0; i < 5; i++ {
		f.AddImage("i.jpg", time.Now().Add(-time.Duration(i)*time.Hour), color.RGBA{}, tag.ID)
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/api/assets/"+v.ID+"/video/playback", nil)
	req.Header.Set("x-api-key", "k")
	req.Header.Set("Range", "bytes=0-15")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 206 || string(b) != "0123456789abcdef" {
		t.Fatalf("range: %d %q", res.StatusCode, b)
	}
	// no key
	res, _ = http.Get(srv.URL + "/api/tags")
	if res.StatusCode != 401 {
		t.Fatalf("no key: %d", res.StatusCode)
	}
}

func TestConformanceCatchesBadResponse(t *testing.T) {
	bad := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"x"}`) // TagResponseDto lacks required fields
	})
	c, err := NewConformance(bad)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c)
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/tags/" + NewUUID())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if len(c.Violations()) != 1 || !strings.Contains(c.Violations()[0], "response") {
		t.Fatalf("expected one response violation, got %v", c.Violations())
	}
}
