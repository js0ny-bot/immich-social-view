package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const hash = "$2a$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW"

// fixture writes secret files into a temp app dir and returns an env.
func fixture(t *testing.T, extra map[string]string) (string, func(string) string) {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "key"), []byte("  secret-key\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "pw"), []byte(hash+"\n"), 0o600)
	m := map[string]string{
		EnvAppDir:                                dir,
		"IMMICH_SOCIAL_VIEW_IMMICH_URL":          "http://immich:2283",
		"IMMICH_SOCIAL_VIEW_IMMICH_API_KEY_FILE": "key", // relative to app dir
		"IMMICH_SOCIAL_VIEW_IMMICH_TAG":          "social",
		"IMMICH_SOCIAL_VIEW_PASSWORD_FILE":       "pw",
	}
	for k, v := range extra {
		m[k] = v
	}
	return dir, func(k string) string { return m[k] }
}

func TestEnvOnlyAndDefaults(t *testing.T) {
	dir, env := fixture(t, map[string]string{"LOG_LEVEL": "debug", "IMMICH_SOCIAL_VIEW_COOKIE_SECURE": "true"})
	c, err := Load(Options{Getenv: env})
	if err != nil {
		t.Fatal(err)
	}
	if c.ImmichAPIKey != "secret-key" || c.PasswordHash != hash || c.Password != "" {
		t.Fatalf("secrets: %+v", c)
	}
	if c.Database != filepath.Join(dir, "immich-social-view.db") || c.Listen != "127.0.0.1:8080" ||
		c.Level != slog.LevelDebug || !c.CookieSecure || c.Backend.Immich.ScopeCacheTTL.Duration != time.Minute || c.File != "" {
		t.Fatalf("%+v", c)
	}
}

func TestPrecedenceFlagEnvFileDefault(t *testing.T) {
	dir, env := fixture(t, map[string]string{"IMMICH_SOCIAL_VIEW_LISTEN": "env:1", "LOG_LEVEL": "warn"})
	os.WriteFile(filepath.Join(dir, DefaultFileName), []byte(`
listen = "file:1"
log_level = "error"
database = "/abs/db.sqlite"
[immich]
tag = "from-file"
scope_cache_ttl = "10s"
`), 0o600)
	c, err := Load(Options{Getenv: env, Flags: map[string]string{"log-level": "debug"}})
	if err != nil {
		t.Fatal(err)
	}
	// flag > env > file > default
	if c.Level != slog.LevelDebug || c.Listen != "env:1" || c.Backend.Immich.Tag != "social" ||
		c.Database != "/abs/db.sqlite" || c.Backend.Immich.ScopeCacheTTL.Duration != 10*time.Second || c.SessionTTL.Duration != 720*time.Hour {
		t.Fatalf("%+v", c)
	}
	if c.File != filepath.Join(dir, DefaultFileName) {
		t.Fatalf("default config file not picked up: %q", c.File)
	}
}

func TestExplicitConfigMustExist(t *testing.T) {
	_, env := fixture(t, nil)
	if _, err := Load(Options{ConfigPath: "/nonexistent/c.toml", Getenv: env}); err == nil {
		t.Fatal("missing explicit config accepted")
	}
}

func TestSecretFiles(t *testing.T) {
	dir, env := fixture(t, nil)
	os.WriteFile(filepath.Join(dir, "empty"), []byte(" \n"), 0o600)
	os.WriteFile(filepath.Join(dir, "plain"), []byte("hunter2\n"), 0o600)
	_, err := Load(Options{Getenv: env, Flags: map[string]string{"immich-api-key-file": "empty", "password-file": "missing"}})
	if err == nil || !strings.Contains(err.Error(), "immich.api_key_file") || !strings.Contains(err.Error(), "is empty") ||
		!strings.Contains(err.Error(), "auth.password_file") {
		t.Fatalf("got %v", err)
	}
	c, err := Load(Options{Getenv: env, Flags: map[string]string{"password-file": "plain"}})
	if err != nil || c.Password != "hunter2" || c.PasswordHash != "" {
		t.Fatalf("plain password file: %v %+v", err, c)
	}
}

func TestValidationCollectsErrors(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.toml")
	os.WriteFile(cfg, []byte("api_key = \"inline\"\n"), 0o600)
	if _, err := Load(Options{ConfigPath: cfg, Getenv: func(k string) string { return map[string]string{EnvAppDir: dir}[k] }}); err == nil ||
		!strings.Contains(err.Error(), "unknown keys: api_key") {
		t.Errorf("inline secret / unknown key not rejected: %v", err)
	}
	_, err := Load(Options{Getenv: func(k string) string {
		return map[string]string{EnvAppDir: dir, "IMMICH_SOCIAL_VIEW_IMMICH_URL": "ftp://x", "LOG_LEVEL": "loud", "IMMICH_SOCIAL_VIEW_SESSION_TTL": "soon"}[k]
	}})
	for _, want := range []string{"immich.url", "http(s)", "log_level", "session_ttl", "immich.tag", "immich.api_key_file: is required", "auth.password_file: is required"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing error about %q: %v", want, err)
		}
	}
}

func TestBackendTables(t *testing.T) {
	dir, env := fixture(t, nil)
	getenv := func(key string) string {
		if strings.HasPrefix(key, "IMMICH_SOCIAL_VIEW_IMMICH_") {
			return ""
		}
		return env(key)
	}
	if err := os.Mkdir(filepath.Join(dir, "media"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, DefaultFileName)
	local := "[backend.local]\ndirectory = \"media\"\n"
	if err := os.WriteFile(file, []byte(local), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(Options{Getenv: getenv})
	if err != nil {
		t.Fatal(err)
	}
	if c.Backend.Default != "local" || c.Backend.Local.Directory != filepath.Join(dir, "media") || c.ImmichAPIKey != "" {
		t.Fatalf("local backend config: %+v", c.Backend)
	}

	both := `
[backend]
default = "local"
[backend.immich]
url = "http://immich:2283"
api_key_file = "key"
tag = "social"
scope_cache_ttl = "0s"
` + local
	if err := os.WriteFile(file, []byte(both), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(Options{Getenv: getenv})
	if err != nil {
		t.Fatal(err)
	}
	if c.Backend.Default != "local" || c.Backend.Immich.Tag != "social" ||
		c.Backend.Immich.ScopeCacheTTL.Duration != 0 || c.ImmichAPIKey != "secret-key" {
		t.Fatalf("mixed backend config: %+v", c.Backend)
	}
	if err := os.WriteFile(file, []byte(local+"tag = \"unexpected\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(Options{Getenv: getenv}); err == nil || !strings.Contains(err.Error(), "backend.local.tag") {
		t.Fatalf("local tag must be rejected: %v", err)
	}
}
