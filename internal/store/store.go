// Package store keeps posts and opaque media references in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// migrations are applied in order; PRAGMA user_version records progress.
// Never edit a released migration, append a new one.
//
// Schema notes (room for threads): a post owns its text and an ordered list
// of asset references. The asset_id column also accepts source-qualified IDs.
// A future "thread" is planned as a new table
// threads(id, created_at, ...) plus posts.thread_id/posts.thread_position,
// back-filled so every existing post becomes a one-post thread. Nothing here
// assumes one post == one timeline entry except the List query.
var migrations = []string{
	`CREATE TABLE meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	CREATE TABLE posts (
		id          INTEGER PRIMARY KEY,
		body        TEXT    NOT NULL DEFAULT '',
		body_format TEXT    NOT NULL DEFAULT 'markdown' CHECK (body_format IN ('markdown', 'plain')),
		created_at  INTEGER NOT NULL, -- unix ms
		updated_at  INTEGER NOT NULL  -- unix ms
	);
	CREATE INDEX posts_created ON posts (created_at DESC, id DESC);
	CREATE TABLE post_assets (
		post_id  INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
		position INTEGER NOT NULL,
		asset_id TEXT    NOT NULL, -- Immich asset UUID
		PRIMARY KEY (post_id, position),
		UNIQUE (post_id, asset_id)
	);
	CREATE INDEX post_assets_asset ON post_assets (asset_id);`,
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func Open(path string) (*Store, error) {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// A single connection serialises writers; load is tiny (single user).
	db.SetMaxOpenConns(1)
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// SetClock overrides the time source (tests).
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this binary (%d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Meta returns a value from the key/value table, or "" if absent.
func (s *Store) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// MetaGetOrInit returns the stored value for key, storing init() first if
// absent.
func (s *Store) MetaGetOrInit(ctx context.Context, key string, init func() (string, error)) (string, error) {
	if v, err := s.Meta(ctx, key); err != nil || v != "" {
		return v, err
	}
	nv, err := init()
	if err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, "INSERT OR IGNORE INTO meta (key, value) VALUES (?, ?)", key, nv); err != nil {
		return "", err
	}
	return s.Meta(ctx, key)
}

type Format string

const (
	FormatMarkdown Format = "markdown"
	FormatPlain    Format = "plain"
)

func (f Format) Valid() bool { return f == FormatMarkdown || f == FormatPlain }

type Post struct {
	ID        int64
	Body      string
	Format    Format
	AssetIDs  []string // ordered
	CreatedAt time.Time
	UpdatedAt time.Time
}

type PostInput struct {
	Body     string
	Format   Format
	AssetIDs []string
}

func (in PostInput) check() error {
	if !in.Format.Valid() {
		return fmt.Errorf("invalid body format %q", in.Format)
	}
	seen := make(map[string]bool, len(in.AssetIDs))
	for _, id := range in.AssetIDs {
		if seen[id] {
			return fmt.Errorf("asset %s listed twice", id)
		}
		seen[id] = true
	}
	return nil
}

func (s *Store) CreatePost(ctx context.Context, in PostInput) (*Post, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	now := s.now().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		"INSERT INTO posts (body, body_format, created_at, updated_at) VALUES (?, ?, ?, ?)",
		in.Body, string(in.Format), now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := insertAssets(ctx, tx, id, in.AssetIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetPost(ctx, id)
}

func insertAssets(ctx context.Context, tx *sql.Tx, postID int64, ids []string) error {
	for i, a := range ids {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO post_assets (post_id, position, asset_id) VALUES (?, ?, ?)", postID, i, a); err != nil {
			return err
		}
	}
	return nil
}

// UpdatePost replaces text and the asset list of a post; created_at is kept.
func (s *Store) UpdatePost(ctx context.Context, id int64, in PostInput) (*Post, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		"UPDATE posts SET body = ?, body_format = ?, updated_at = ? WHERE id = ?",
		in.Body, string(in.Format), s.now().UnixMilli(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM post_assets WHERE post_id = ?", id); err != nil {
		return nil, err
	}
	if err := insertAssets(ctx, tx, id, in.AssetIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetPost(ctx, id)
}

func (s *Store) DeletePost(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM posts WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetPost(ctx context.Context, id int64) (*Post, error) {
	p := &Post{ID: id}
	var format string
	var c, u int64
	err := s.db.QueryRowContext(ctx,
		"SELECT body, body_format, created_at, updated_at FROM posts WHERE id = ?", id).
		Scan(&p.Body, &format, &c, &u)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Format, p.CreatedAt, p.UpdatedAt = Format(format), time.UnixMilli(c).UTC(), time.UnixMilli(u).UTC()
	if err := s.loadAssets(ctx, []*Post{p}); err != nil {
		return nil, err
	}
	return p, nil
}

// Cursor marks a position in the newest-first timeline.
type Cursor struct {
	CreatedAt int64 // unix ms
	ID        int64
}

// ListPosts returns up to limit posts, newest first, strictly older than
// before (if non-nil), and the cursor for the next page (nil at the end).
func (s *Store) ListPosts(ctx context.Context, before *Cursor, limit int) ([]*Post, *Cursor, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := "SELECT id, body, body_format, created_at, updated_at FROM posts"
	args := []any{}
	if before != nil {
		q += " WHERE (created_at, id) < (?, ?)"
		args = append(args, before.CreatedAt, before.ID)
	}
	q += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, err
	}
	var posts []*Post
	for rows.Next() {
		p := &Post{}
		var format string
		var c, u int64
		if err := rows.Scan(&p.ID, &p.Body, &format, &c, &u); err != nil {
			rows.Close()
			return nil, nil, err
		}
		p.Format, p.CreatedAt, p.UpdatedAt = Format(format), time.UnixMilli(c).UTC(), time.UnixMilli(u).UTC()
		posts = append(posts, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *Cursor
	if len(posts) > limit {
		posts = posts[:limit]
		last := posts[limit-1]
		next = &Cursor{CreatedAt: last.CreatedAt.UnixMilli(), ID: last.ID}
	}
	if err := s.loadAssets(ctx, posts); err != nil {
		return nil, nil, err
	}
	return posts, next, nil
}

func (s *Store) loadAssets(ctx context.Context, posts []*Post) error {
	if len(posts) == 0 {
		return nil
	}
	byID := make(map[int64]*Post, len(posts))
	q := "SELECT post_id, asset_id FROM post_assets WHERE post_id IN ("
	args := make([]any, 0, len(posts))
	for i, p := range posts {
		byID[p.ID] = p
		p.AssetIDs = []string{}
		if i > 0 {
			q += ","
		}
		q += "?"
		args = append(args, p.ID)
	}
	q += ") ORDER BY post_id, position"
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var pid int64
		var aid string
		if err := rows.Scan(&pid, &aid); err != nil {
			return err
		}
		byID[pid].AssetIDs = append(byID[pid].AssetIDs, aid)
	}
	return rows.Err()
}

// IsReferenced reports whether any post uses the asset.
func (s *Store) IsReferenced(ctx context.Context, assetID string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM post_assets WHERE asset_id = ? LIMIT 1", assetID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
