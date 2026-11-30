package immich_test

import (
	"context"
	"errors"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"immich-social-view/internal/fakeimmich"
	"immich-social-view/internal/immich"
)

func setup(t *testing.T) (*fakeimmich.Server, *immich.Client) {
	t.Helper()
	f := fakeimmich.New("key")
	c, err := fakeimmich.NewConformance(f)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c)
	t.Cleanup(func() {
		srv.Close()
		if v := c.Violations(); len(v) > 0 {
			t.Errorf("OpenAPI violations:\n%s", strings.Join(v, "\n"))
		}
	})
	return f, immich.New(srv.URL, "key", srv.Client())
}

func TestResolveTag(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	a := f.AddTag("family")
	b := f.AddTag("trips/2026")
	f.AddTag("work/2026")
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{a.ID: a.ID, "family": a.ID, "trips/2026": b.ID, " family ": a.ID} {
		got, err := c.ResolveTag(ctx, ref)
		if err != nil || got.ID != want {
			t.Errorf("ResolveTag(%q) = %v, %v", ref, got, err)
		}
	}
	if _, err := c.ResolveTag(ctx, "2026"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("ambiguous name: %v", err)
	}
	if _, err := c.ResolveTag(ctx, "nope"); err == nil {
		t.Error("missing tag resolved")
	}
	if _, err := c.ResolveTag(ctx, fakeimmich.NewUUID()); !errors.Is(err, immich.ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}

func TestAssetsByTagPaginatesNewestFirst(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	tag := f.AddTag("s")
	child := f.AddTag("s/child")
	other := f.AddTag("o")
	base := time.Now()
	want := map[string]bool{}
	for i := 0; i < 7; i++ {
		tg := tag.ID
		if i == 3 {
			tg = child.ID
		}
		want[f.AddImage("x", base.Add(-time.Duration(i)*time.Hour), color.RGBA{}, tg).ID] = true
	}
	f.AddImage("other", base, color.RGBA{}, other.ID)
	tr := f.AddImage("trashed", base, color.RGBA{}, tag.ID)
	f.SetTrashed(tr.ID, true)

	var got []immich.Asset
	cursor := ""
	for i := 0; i < 10; i++ {
		p, err := c.AssetsByTag(ctx, tag.ID, cursor, 3)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, p.Items...)
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if len(got) != 7 {
		t.Fatalf("got %d assets, want 7", len(got))
	}
	for i, a := range got {
		if !want[a.ID] {
			t.Errorf("unexpected asset %s", a.ID)
		}
		if i > 0 && a.FileCreatedAt > got[i-1].FileCreatedAt {
			t.Error("not newest first")
		}
	}
}

func TestAssetAndHasTag(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	tag := f.AddTag("s")
	child := f.AddTag("s/c")
	sibling := f.AddTag("sx") // prefix of name but not a descendant
	tagRef := &immich.Tag{ID: tag.ID, Value: tag.Value}
	for tg, want := range map[string]bool{tag.ID: true, child.ID: true, sibling.ID: false} {
		a := f.AddImage("x", time.Now(), color.RGBA{}, tg)
		got, err := c.Asset(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.HasTag(tagRef) != want {
			t.Errorf("tag %s: HasTag=%v want %v", tg, !want, want)
		}
	}
	if _, err := c.Asset(ctx, fakeimmich.NewUUID()); !errors.Is(err, immich.ErrNotFound) {
		t.Errorf("missing asset: %v", err)
	}
	if _, err := c.Asset(ctx, "../server/ping"); !errors.Is(err, immich.ErrNotFound) {
		t.Errorf("non-uuid id should be rejected locally: %v", err)
	}
}

func TestOpenMediaForwardsRange(t *testing.T) {
	f, c := setup(t)
	tag := f.AddTag("s")
	v := f.AddVideo("v", time.Now(), tag.ID)
	h := http.Header{}
	h.Set("Range", "bytes=16-31")
	h.Set("Cookie", "should-not-be-forwarded=1")
	resp, err := c.OpenMedia(context.Background(), v.ID, immich.MediaVideo, h)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 206 || resp.Header.Get("Content-Range") != "bytes 16-31/65536" {
		t.Fatalf("status %d range %q", resp.StatusCode, resp.Header.Get("Content-Range"))
	}
}

func TestBadAPIKey(t *testing.T) {
	f := fakeimmich.New("right")
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := immich.New(srv.URL+"/api/", "wrong", nil)
	_, err := c.Tags(context.Background())
	var se *immich.StatusError
	if !errors.As(err, &se) || se.Code != 401 || errors.Is(err, immich.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}
