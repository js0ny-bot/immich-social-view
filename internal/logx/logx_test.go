package logx

import (
	"bytes"
	"log/slog"
	"regexp"
	"testing"
)

func TestFormat(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf, slog.LevelInfo)
	Module(l, "auth.session").Warn("Session expired", "user", "me", "why", "too old")
	l.Debug("hidden")
	Module(l, "immich").With("tag", "social").Error("boom", slog.Group("req", "status", 502))
	l.Info("plain")
	re := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d[+-]\d\d:\d\d \[WARN\] auth\.session Session expired user=me why="too old"
\S+ \[ERROR\] immich boom tag=social req\.status=502
\S+ \[INFO\] main plain
$`)
	if !re.MatchString(buf.String()) {
		t.Fatalf("unexpected output:\n%s", buf.String())
	}
}
