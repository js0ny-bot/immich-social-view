package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestEnvOnly(t *testing.T) {
	c, err := Load("", env(map[string]string{
		"ISV_IMMICH_URL": "http://immich:2283", "ISV_IMMICH_API_KEY": "k", "ISV_TAG": "social",
		"ISV_PASSWORD": "pw", "ISV_SESSION_TTL": "1h", "ISV_COOKIE_SECURE": "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:8080" || c.SessionTTL.Duration != time.Hour || !c.CookieSecure || c.ScopeCacheTTL.Duration != time.Minute {
		t.Fatalf("%+v", c)
	}
}

func TestFileThenEnvOverride(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	os.WriteFile(keyFile, []byte("secret-key\n"), 0o600)
	cfg := filepath.Join(dir, "c.toml")
	os.WriteFile(cfg, []byte(`
immich_url = "https://photos.example"
immich_api_key_file = "`+keyFile+`"
tag = "a/b"
password_hash = "$2a$12$abcdefghijklmnopqrstuv"
database = "/var/lib/isv/db.sqlite"
listen = ":9000"
scope_cache_ttl = "10s"
`), 0o600)
	c, err := Load(cfg, env(map[string]string{"ISV_LISTEN": "127.0.0.1:1"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ImmichAPIKey != "secret-key" || c.Listen != "127.0.0.1:1" || c.Tag != "a/b" || c.ScopeCacheTTL.Duration != 10*time.Second {
		t.Fatalf("%+v", c)
	}
}

func TestValidation(t *testing.T) {
	_, err := Load("", env(nil))
	for _, want := range []string{"immich_url", "immich_api_key", "tag", "password"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing error about %s: %v", want, err)
		}
	}
	_, err = Load("", env(map[string]string{"ISV_IMMICH_URL": "ftp://x", "ISV_IMMICH_API_KEY": "k", "ISV_TAG": "t",
		"ISV_PASSWORD": "a", "ISV_PASSWORD_HASH": "$2a$x"}))
	if err == nil || !strings.Contains(err.Error(), "http(s)") || !strings.Contains(err.Error(), "only one") {
		t.Errorf("got %v", err)
	}
	cfg := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(cfg, []byte("typo_key = 1\n"), 0o600)
	if _, err := Load(cfg, env(nil)); err == nil || !strings.Contains(err.Error(), "unknown keys") {
		t.Errorf("unknown key not rejected: %v", err)
	}
}

func TestPasswordFileDetectsHash(t *testing.T) {
	dir := t.TempDir()
	pf := filepath.Join(dir, "pw")
	os.WriteFile(pf, []byte("$2a$12$abcdefghijklmnopqrstuv\n"), 0o600)
	c, err := Load("", env(map[string]string{"ISV_IMMICH_URL": "http://x", "ISV_IMMICH_API_KEY": "k", "ISV_TAG": "t", "ISV_PASSWORD_FILE": pf}))
	if err != nil {
		t.Fatal(err)
	}
	if c.PasswordHash == "" || c.Password != "" {
		t.Fatalf("%+v", c)
	}
}
