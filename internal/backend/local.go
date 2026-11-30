package backend

import (
	"context"
	"encoding/base64"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type Local struct {
	root *os.Root
}

func OpenLocal(directory string) (*Local, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	return &Local{root: root}, nil
}

func (l *Local) Close() error { return l.root.Close() }

type localFormat struct {
	mime  string
	video bool
}

var localFormats = map[string]localFormat{
	".jpg":  {mime: "image/jpeg"},
	".jpeg": {mime: "image/jpeg"},
	".png":  {mime: "image/png"},
	".gif":  {mime: "image/gif"},
	".webp": {mime: "image/webp"},
	".avif": {mime: "image/avif"},
	".mp4":  {mime: "video/mp4", video: true},
	".webm": {mime: "video/webm", video: true},
}

func localID(name string) string { return base64.RawURLEncoding.EncodeToString([]byte(name)) }

func localPath(id string) (string, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(id)
	name := string(decoded)
	if err != nil || name == "." || !fs.ValidPath(name) || localID(name) != id {
		return "", false
	}
	for component := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(component, ".") {
			return "", false
		}
	}
	return name, true
}

// walkKey orders paths the way WalkDir orders directory entries.
func walkKey(name string) string { return strings.ReplaceAll(name, "/", "\x00") }

func (l *Local) List(ctx context.Context, cursor string, size int) ([]Asset, string, error) {
	var after string
	if cursor != "" {
		name, ok := localPath(cursor)
		if !ok {
			return nil, "", ErrInvalidCursor
		}
		after = walkKey(name)
	}
	items := make([]Asset, 0, size)
	var next string
	err := fs.WalkDir(l.root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || walkKey(name) <= after {
			return nil
		}
		id := localID(name)
		asset := l.check(id)
		if asset.Status != OK {
			return nil
		}
		if len(items) == size {
			next = items[len(items)-1].ID
			return fs.SkipAll
		}
		items = append(items, asset)
		return nil
	})
	return items, next, err
}

func (l *Local) CheckMany(ctx context.Context, ids []string) map[string]Asset {
	items := make(map[string]Asset, len(ids))
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if _, seen := items[id]; !seen {
			items[id] = l.check(id)
		}
	}
	return items
}

func (l *Local) check(id string) Asset {
	item := Asset{ID: id, Status: Missing}
	f, info, format, err := l.open(id)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			item.Status = Unavailable
		}
		return item
	}
	defer f.Close()
	item.Status = OK
	item.Type = "IMAGE"
	item.FileName = info.Name()
	if format.video {
		item.Type = "VIDEO"
		item.WithoutThumbnail = true
	} else if dimensions, _, err := image.DecodeConfig(io.LimitReader(f, 512<<10)); err == nil {
		item.Width, item.Height = &dimensions.Width, &dimensions.Height
	}
	return item
}

func (l *Local) open(id string) (*os.File, fs.FileInfo, localFormat, error) {
	name, ok := localPath(id)
	format, supported := localFormats[strings.ToLower(path.Ext(name))]
	if !ok || !supported {
		return nil, nil, format, ErrNotFound
	}
	native, err := filepath.Localize(name)
	if err != nil {
		return nil, nil, format, ErrNotFound
	}
	// Match the catalog: no symlinks, special files, or hidden paths.
	// Root also prevents following symlinks out of the media directory
	// if the tree changes between the checks and open.
	var part string
	for component := range strings.SplitSeq(native, string(filepath.Separator)) {
		part = filepath.Join(part, component)
		info, err := l.root.Lstat(part)
		if err != nil {
			return nil, nil, format, localFileError(err)
		}
		if (part == native && !info.Mode().IsRegular()) || (part != native && !info.IsDir()) {
			return nil, nil, format, ErrNotFound
		}
	}
	f, err := l.root.Open(native)
	if err != nil {
		return nil, nil, format, localFileError(err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err != nil {
			return nil, nil, format, localFileError(err)
		}
		return nil, nil, format, ErrNotFound
	}
	return f, info, format, nil
}

func localFileError(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

func (l *Local) ServeMedia(w http.ResponseWriter, r *http.Request, id string, kind Kind) error {
	f, info, format, err := l.open(id)
	if err != nil {
		return err
	}
	defer f.Close()
	switch kind {
	case Thumbnail, Preview:
		if format.video {
			return ErrNotFound
		}
	case Video:
		if !format.video {
			return ErrNotFound
		}
	case Original:
	default:
		return ErrNotFound
	}
	w.Header().Set("Content-Type", format.mime)
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	return nil
}
