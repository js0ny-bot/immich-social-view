package scope_test

import (
	"context"
	"image/color"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"immich-social-view/internal/fakeimmich"
	"immich-social-view/internal/immich"
	"immich-social-view/internal/scope"
)

func TestStatusesAndCache(t *testing.T) {
	f := fakeimmich.New("k")
	srv := httptest.NewServer(f)
	defer srv.Close()
	tag := f.AddTag("social")
	other := f.AddTag("other")
	ok := f.AddImage("ok", time.Now(), color.RGBA{}, tag.ID)
	un := f.AddImage("untagged", time.Now(), color.RGBA{}, other.ID)
	tr := f.AddImage("trashed", time.Now(), color.RGBA{}, tag.ID)
	f.SetTrashed(tr.ID, true)
	gone := fakeimmich.NewUUID()

	now := time.Now()
	c := scope.New(immich.New(srv.URL, "k", nil), "social", time.Minute)
	c.SetClock(func() time.Time { return now })
	ctx := context.Background()
	res := c.CheckMany(ctx, []string{ok.ID, un.ID, tr.ID, gone, "not-a-uuid", ok.ID})
	for id, want := range map[string]scope.Status{ok.ID: scope.OK, un.ID: scope.Untagged, tr.ID: scope.Trashed, gone: scope.Missing, "not-a-uuid": scope.Missing} {
		if res[id].Status != want {
			t.Errorf("%s: %s, want %s", id, res[id].Status, want)
		}
	}

	// Within TTL the cached answer is used even after the asset changes...
	f.SetTagged(ok.ID, tag.ID, false)
	f.ResetRequests()
	if r, _ := c.Check(ctx, ok.ID); r.Status != scope.OK {
		t.Fatalf("cached: %s", r.Status)
	}
	if n := len(f.RequestLog()); n != 0 {
		t.Fatalf("cache hit made %d requests", n)
	}
	// ...and after expiry the change is seen.
	now = now.Add(2 * time.Minute)
	if r, _ := c.Check(ctx, ok.ID); r.Status != scope.Untagged {
		t.Fatalf("after expiry: %s", r.Status)
	}
	// Forget forces a re-check.
	f.SetTagged(ok.ID, tag.ID, true)
	c.Forget(ok.ID)
	if r, _ := c.Check(ctx, ok.ID); r.Status != scope.OK {
		t.Fatalf("after forget: %s", r.Status)
	}
}

func TestUnavailable(t *testing.T) {
	f := fakeimmich.New("k")
	srv := httptest.NewServer(f)
	f.AddTag("social")
	c := scope.New(immich.New(srv.URL, "k", nil), "social", time.Minute)
	srv.Close() // Immich down
	r, err := c.Check(context.Background(), fakeimmich.NewUUID())
	if r.Status != scope.Unavailable || err == nil {
		t.Fatalf("%v %v", r, err)
	}
	if !strings.Contains(err.Error(), "connect") && !strings.Contains(err.Error(), "refused") {
		t.Logf("error: %v", err)
	}
}

func TestTagReResolved(t *testing.T) {
	f := fakeimmich.New("k")
	srv := httptest.NewServer(f)
	defer srv.Close()
	old := f.AddTag("social")
	now := time.Now()
	c := scope.New(immich.New(srv.URL, "k", nil), "social", time.Hour)
	c.SetClock(func() time.Time { return now })
	ctx := context.Background()
	a := f.AddImage("a", now, color.RGBA{}, old.ID)
	if r, _ := c.Check(ctx, a.ID); r.Status != scope.OK {
		t.Fatal(r.Status)
	}
	// The tag is deleted and recreated under the same name in Immich.
	f.DeleteTag(old.ID)
	nt := f.AddTag("social")
	now = now.Add(scope.TagRefresh + time.Second)
	got, err := c.Tag(ctx)
	if err != nil || got.ID != nt.ID {
		t.Fatalf("tag not re-resolved: %v %v", got, err)
	}
	// Cached verdicts about the old tag were dropped.
	if r, _ := c.Check(ctx, a.ID); r.Status != scope.Untagged {
		t.Fatalf("stale verdict: %s", r.Status)
	}
	// Immich unreachable: the last known tag keeps working.
	srv.Close()
	now = now.Add(scope.TagRefresh + time.Second)
	if got, err := c.Tag(ctx); err != nil || got.ID != nt.ID {
		t.Fatalf("lost tag while Immich down: %v %v", got, err)
	}
}
