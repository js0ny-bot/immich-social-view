// Package backend defines the capabilities of a media source.
package backend

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"immich-social-view/internal/immich"
)

const (
	ImmichName = "immich"
	LocalName  = "local"
)

type Status string

const (
	OK          Status = "ok"
	Missing     Status = "missing"
	Trashed     Status = "trashed"
	Untagged    Status = "untagged"
	Unavailable Status = "unavailable"
)

type Asset struct {
	ID               string `json:"id"`
	Status           Status `json:"status"`
	Type             string `json:"type,omitempty"`
	Width            *int   `json:"width,omitempty"`
	Height           *int   `json:"height,omitempty"`
	Duration         *int   `json:"durationMs,omitempty"`
	TakenAt          string `json:"takenAt,omitempty"`
	FileName         string `json:"fileName,omitempty"`
	WithoutThumbnail bool   `json:"withoutThumbnail,omitempty"`
}

type Kind string

const (
	Thumbnail Kind = "thumbnail"
	Preview   Kind = "preview"
	Original  Kind = "original"
	Video     Kind = "video"
)

var (
	ErrNotFound      = errors.New("media not found")
	ErrInvalidCursor = errors.New("invalid media cursor")
)

type Source interface {
	// List returns eligible assets with IDs scoped to this source.
	List(ctx context.Context, cursor string, size int) ([]Asset, string, error)
	CheckMany(ctx context.Context, ids []string) map[string]Asset
	// ServeMedia checks eligibility and serves ranges where supported.
	// An error is returned only before writing the response.
	ServeMedia(w http.ResponseWriter, r *http.Request, id string, kind Kind) error
}

var sourceID = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
var assetID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// SplitRef resolves the IDs stored on posts. Legacy bare UUIDs always belong
// to Immich, regardless of the current default source.
func SplitRef(ref string) (source, id string, valid bool) {
	if immich.IsUUID(ref) {
		return ImmichName, strings.ToLower(ref), true
	}
	source, id, valid = strings.Cut(ref, ":")
	return source, id, valid && source != ImmichName && sourceID.MatchString(source) && assetID.MatchString(id)
}

func Ref(source, id string) string {
	if source == ImmichName {
		return strings.ToLower(id)
	}
	return source + ":" + id
}
