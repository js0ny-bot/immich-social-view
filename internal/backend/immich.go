package backend

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"immich-social-view/internal/immich"
	"immich-social-view/internal/scope"
)

type Immich struct {
	client *immich.Client
	scope  *scope.Checker
}

func NewImmich(client *immich.Client, tag string, ttl time.Duration) *Immich {
	return &Immich{client: client, scope: scope.New(client, tag, ttl)}
}

func (im *Immich) Tag(ctx context.Context) (*immich.Tag, error) {
	return im.scope.Tag(ctx)
}

func (im *Immich) List(ctx context.Context, cursor string, size int) ([]Asset, string, error) {
	tag, err := im.Tag(ctx)
	if err != nil {
		return nil, "", err
	}
	page, err := im.client.AssetsByTag(ctx, tag.ID, cursor, size)
	if err != nil {
		return nil, "", err
	}
	im.scope.Remember(page.Items)
	items := make([]Asset, 0, len(page.Items))
	for i := range page.Items {
		a := &page.Items[i]
		if !a.IsTrashed {
			items = append(items, immichAsset(a.ID, scope.Result{Status: scope.OK, Asset: a}))
		}
	}
	return items, page.NextCursor, nil
}

func (im *Immich) CheckMany(ctx context.Context, ids []string) map[string]Asset {
	results := im.scope.CheckMany(ctx, ids)
	assets := make(map[string]Asset, len(results))
	for id, result := range results {
		assets[id] = immichAsset(id, result)
	}
	return assets
}

func immichAsset(id string, result scope.Result) Asset {
	v := Asset{ID: id, Status: Status(result.Status)}
	if result.Status == scope.OK && result.Asset != nil {
		a := result.Asset
		v.Type, v.Width, v.Height, v.Duration = a.Type, a.Width, a.Height, a.Duration
		v.TakenAt, v.FileName = a.LocalDateTime, a.OriginalFileName
	}
	return v
}

var immichKinds = map[Kind]immich.MediaKind{
	Thumbnail: immich.MediaThumbnail,
	Preview:   immich.MediaPreview,
	Original:  immich.MediaOriginal,
	Video:     immich.MediaVideo,
}

var passResponseHeaders = []string{
	"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges",
	"ETag", "Last-Modified", "Content-Disposition",
}

func (im *Immich) ServeMedia(w http.ResponseWriter, r *http.Request, id string, kind Kind) error {
	res, err := im.scope.Check(r.Context(), id)
	if res.Status == scope.Unavailable {
		return err
	}
	if !res.Status.Valid() || (kind == Video && res.Asset != nil && res.Asset.Type != "VIDEO") {
		return ErrNotFound
	}
	resp, err := im.client.OpenMedia(r.Context(), id, immichKinds[kind], r.Header)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusNotModified, http.StatusRequestedRangeNotSatisfiable:
	case http.StatusNotFound, http.StatusBadRequest:
		im.scope.Forget(id)
		return ErrNotFound
	default:
		return fmt.Errorf("Immich media response: HTTP %d", resp.StatusCode)
	}
	for _, k := range passResponseHeaders {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	// Keep tag removal and deletion effective within minutes.
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		io.Copy(w, resp.Body)
	}
	return nil
}
