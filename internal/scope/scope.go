// Package scope decides which Immich assets belong to this app: an asset is
// in scope while it exists, is not trashed and carries the configured tag
// (or a descendant tag). Results are cached briefly.
//
// The same check drives both the media proxy (out-of-scope assets are never
// served) and the "invalid" placeholders on the timeline.
package scope

import (
	"context"
	"errors"
	"sync"
	"time"

	"immich-social-view/internal/immich"
)

type Status string

const (
	OK       Status = "ok"
	Missing  Status = "missing"  // deleted in Immich (or no access)
	Trashed  Status = "trashed"  // in Immich's trash
	Untagged Status = "untagged" // no longer carries the tag
	// Unavailable means Immich could not be asked; not cached.
	Unavailable Status = "unavailable"
)

// Valid reports whether media for an asset with this status may be shown.
func (s Status) Valid() bool { return s == OK }

// Invalid reports whether the asset is definitively gone from the scope.
func (s Status) Invalid() bool { return s == Missing || s == Trashed || s == Untagged }

type Result struct {
	Status Status
	Asset  *immich.Asset // nil unless Status is OK/Trashed/Untagged
}

type entry struct {
	res     Result
	expires time.Time
}

type Checker struct {
	client *immich.Client
	tagRef string
	ttl    time.Duration
	now    func() time.Time

	mu         sync.Mutex
	tag        *immich.Tag
	tagExpires time.Time
	cache      map[string]entry
}

func New(c *immich.Client, tagRef string, ttl time.Duration) *Checker {
	return &Checker{client: c, tagRef: tagRef, ttl: ttl, now: time.Now, cache: map[string]entry{}}
}

// TagRefresh bounds how long a resolved tag is trusted, so a tag that is
// renamed or deleted and recreated in Immich is picked up again.
const TagRefresh = 10 * time.Minute

// Tag resolves the configured tag, re-resolving it every TagRefresh. If
// Immich cannot be reached, a previously resolved tag keeps being used.
func (c *Checker) Tag(ctx context.Context) (*immich.Tag, error) {
	c.mu.Lock()
	t, exp := c.tag, c.tagExpires
	c.mu.Unlock()
	if t != nil && c.now().Before(exp) {
		return t, nil
	}
	nt, err := c.client.ResolveTag(ctx, c.tagRef)
	if err != nil {
		var se *immich.StatusError
		if t != nil && !errors.Is(err, immich.ErrNotFound) && !errors.As(err, &se) {
			return t, nil // transport error: keep the last known tag
		}
		return nil, err
	}
	c.mu.Lock()
	if t != nil && t.ID != nt.ID {
		c.cache = map[string]entry{} // verdicts were about the old tag
	}
	c.tag, c.tagExpires = nt, c.now().Add(TagRefresh)
	c.mu.Unlock()
	return nt, nil
}

func (c *Checker) Check(ctx context.Context, id string) (Result, error) {
	if !immich.IsUUID(id) {
		return Result{Status: Missing}, nil
	}
	c.mu.Lock()
	e, ok := c.cache[id]
	c.mu.Unlock()
	if ok && c.now().Before(e.expires) {
		return e.res, nil
	}
	tag, err := c.Tag(ctx)
	if err != nil {
		return Result{Status: Unavailable}, err
	}
	a, err := c.client.Asset(ctx, id)
	var res Result
	switch {
	case errors.Is(err, immich.ErrNotFound):
		res = Result{Status: Missing}
	case err != nil:
		return Result{Status: Unavailable}, err
	case a.IsTrashed:
		res = Result{Status: Trashed, Asset: a}
	case !a.HasTag(tag):
		res = Result{Status: Untagged, Asset: a}
	default:
		res = Result{Status: OK, Asset: a}
	}
	c.store(id, res)
	return res, nil
}

// CheckMany checks ids concurrently (bounded); errors become Unavailable.
func (c *Checker) CheckMany(ctx context.Context, ids []string) map[string]Result {
	out := make(map[string]Result, len(ids))
	var uniq []string
	for _, id := range ids {
		if _, dup := out[id]; !dup {
			out[id] = Result{Status: Unavailable}
			uniq = append(uniq, id)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, id := range uniq {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r, _ := c.Check(ctx, id)
			mu.Lock()
			out[id] = r
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return out
}

// Remember primes the cache with assets known to be in the tag (e.g. from
// a tag search), saving per-asset lookups. Search results lack the tags
// field, so this is the only place membership is asserted without it.
func (c *Checker) Remember(assets []immich.Asset) {
	for i := range assets {
		a := assets[i]
		st := OK
		if a.IsTrashed {
			st = Trashed
		}
		c.store(a.ID, Result{Status: st, Asset: &a})
	}
}

// Forget drops cached knowledge about an asset.
func (c *Checker) Forget(id string) {
	c.mu.Lock()
	delete(c.cache, id)
	c.mu.Unlock()
}

func (c *Checker) store(id string, r Result) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) > 50000 { // crude bound; single user, tiny working set
		c.cache = map[string]entry{}
	}
	c.cache[id] = entry{res: r, expires: c.now().Add(c.ttl)}
}

// SetClock overrides the time source (tests).
func (c *Checker) SetClock(now func() time.Time) { c.now = now }
