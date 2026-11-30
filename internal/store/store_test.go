package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

const (
	a1 = "11111111-1111-4111-8111-111111111111"
	a2 = "22222222-2222-4222-8222-222222222222"
	a3 = "33333333-3333-4333-8333-333333333333"
)

func TestCRUDKeepsAssetOrder(t *testing.T) {
	s, ctx := open(t), context.Background()
	p, err := s.CreatePost(ctx, PostInput{Body: "hi", Format: FormatMarkdown, AssetIDs: []string{a3, a1, a2}})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.AssetIDs; len(got) != 3 || got[0] != a3 || got[1] != a1 || got[2] != a2 {
		t.Fatalf("order: %v", got)
	}
	p2, err := s.UpdatePost(ctx, p.ID, PostInput{Body: "edited", Format: FormatPlain, AssetIDs: []string{a2, a3}})
	if err != nil {
		t.Fatal(err)
	}
	if p2.Body != "edited" || p2.Format != FormatPlain || len(p2.AssetIDs) != 2 || p2.AssetIDs[0] != a2 {
		t.Fatalf("update: %+v", p2)
	}
	if !p2.CreatedAt.Equal(p.CreatedAt) {
		t.Fatal("created_at changed on update")
	}
	if ok, _ := s.IsReferenced(ctx, a1); ok {
		t.Fatal("a1 should no longer be referenced")
	}
	if ok, _ := s.IsReferenced(ctx, a2); !ok {
		t.Fatal("a2 should be referenced")
	}
	if err := s.DeletePost(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPost(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	if ok, _ := s.IsReferenced(ctx, a2); ok {
		t.Fatal("cascade delete of post_assets failed")
	}
	if err := s.DeletePost(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double delete: %v", err)
	}
	if _, err := s.UpdatePost(ctx, 999, PostInput{Format: FormatPlain}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}

func TestRejectsBadInput(t *testing.T) {
	s, ctx := open(t), context.Background()
	if _, err := s.CreatePost(ctx, PostInput{Format: "html"}); err == nil {
		t.Fatal("bad format accepted")
	}
	if _, err := s.CreatePost(ctx, PostInput{Format: FormatPlain, AssetIDs: []string{a1, a1}}); err == nil {
		t.Fatal("duplicate asset accepted")
	}
}

func TestPagination(t *testing.T) {
	s, ctx := open(t), context.Background()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	i := 0
	s.SetClock(func() time.Time { return base.Add(time.Duration(i/2) * time.Minute) }) // pairs share a timestamp
	for ; i < 7; i++ {
		if _, err := s.CreatePost(ctx, PostInput{Body: string(rune('a' + i)), Format: FormatPlain}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	var cur *Cursor
	for page := 0; ; page++ {
		posts, next, err := s.ListPosts(ctx, cur, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range posts {
			got = append(got, p.Body)
		}
		if next == nil {
			break
		}
		if page > 5 {
			t.Fatal("pagination does not terminate")
		}
		cur = next
	}
	if want := "gfedcba"; joined(got) != want {
		t.Fatalf("timeline %q, want %q", joined(got), want)
	}
}

func joined(x []string) (s string) {
	for _, v := range x {
		s += v
	}
	return
}

func TestReopenKeepsDataAndMeta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	ctx := context.Background()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	k1, _ := s.MetaGetOrInit(ctx, "k", func() (string, error) { return "v1", nil })
	s.CreatePost(ctx, PostInput{Body: "x", Format: FormatPlain, AssetIDs: []string{a1}})
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	k2, _ := s.MetaGetOrInit(ctx, "k", func() (string, error) { return "v2", nil })
	if k1 != "v1" || k2 != "v1" {
		t.Fatalf("meta %q %q", k1, k2)
	}
	posts, _, _ := s.ListPosts(ctx, nil, 10)
	if len(posts) != 1 || posts[0].AssetIDs[0] != a1 {
		t.Fatalf("posts after reopen: %+v", posts)
	}
}

func TestRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.db.Exec("PRAGMA user_version = 99")
	s.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("opened a database from the future")
	}
}
