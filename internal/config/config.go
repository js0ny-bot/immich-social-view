// Package config loads settings from an optional TOML file and environment
// variables. Environment variables override the file.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type Config struct {
	// ImmichURL is the base URL of the Immich server, e.g. http://immich:2283
	// (with or without the trailing /api).
	ImmichURL string `toml:"immich_url"`
	// ImmichAPIKey is the API key used for every Immich request. It never
	// leaves the server.
	ImmichAPIKey     string `toml:"immich_api_key"`
	ImmichAPIKeyFile string `toml:"immich_api_key_file"`
	// Tag selects the media in scope: a tag UUID, its full path value
	// (e.g. "social/public") or, if unambiguous, its leaf name.
	Tag string `toml:"tag"`

	// Exactly one of Password / PasswordHash (bcrypt) / PasswordFile.
	Password     string `toml:"password"`
	PasswordHash string `toml:"password_hash"`
	PasswordFile string `toml:"password_file"`

	DatabasePath string `toml:"database"`
	Listen       string `toml:"listen"`

	// CookieSecure sets the Secure flag on the session cookie. Turn it on
	// when the app is only reached over HTTPS (e.g. behind a TLS proxy).
	CookieSecure bool `toml:"cookie_secure"`
	// SessionTTL is how long a login lasts, e.g. "720h".
	SessionTTL Duration `toml:"session_ttl"`
	// ScopeCacheTTL is how long an asset's validity check is cached.
	ScopeCacheTTL Duration `toml:"scope_cache_ttl"`
}

// Duration is a time.Duration that decodes from strings like "90s".
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

func defaults() Config {
	return Config{
		DatabasePath:  "immich-social-view.db",
		Listen:        "127.0.0.1:8080",
		SessionTTL:    Duration{30 * 24 * time.Hour},
		ScopeCacheTTL: Duration{60 * time.Second},
	}
}

// Env variable names.
const (
	EnvConfigFile = "ISV_CONFIG"
)

// Load reads the config file (path from argument, or $ISV_CONFIG if empty)
// and applies ISV_* environment overrides, then validates.
func Load(path string, getenv func(string) string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	c := defaults()
	if path == "" {
		path = getenv(EnvConfigFile)
	}
	if path != "" {
		md, err := toml.DecodeFile(path, &c)
		if err != nil {
			return nil, fmt.Errorf("config file %s: %w", path, err)
		}
		if und := md.Undecoded(); len(und) > 0 {
			return nil, fmt.Errorf("config file %s: unknown keys %v", path, und)
		}
	}
	str := func(dst *string, name string) {
		if v := getenv(name); v != "" {
			*dst = v
		}
	}
	str(&c.ImmichURL, "ISV_IMMICH_URL")
	str(&c.ImmichAPIKey, "ISV_IMMICH_API_KEY")
	str(&c.ImmichAPIKeyFile, "ISV_IMMICH_API_KEY_FILE")
	str(&c.Tag, "ISV_TAG")
	str(&c.Password, "ISV_PASSWORD")
	str(&c.PasswordHash, "ISV_PASSWORD_HASH")
	str(&c.PasswordFile, "ISV_PASSWORD_FILE")
	str(&c.DatabasePath, "ISV_DATABASE")
	str(&c.Listen, "ISV_LISTEN")
	if v := getenv("ISV_COOKIE_SECURE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("ISV_COOKIE_SECURE: %w", err)
		}
		c.CookieSecure = b
	}
	for name, dst := range map[string]*Duration{"ISV_SESSION_TTL": &c.SessionTTL, "ISV_SCOPE_CACHE_TTL": &c.ScopeCacheTTL} {
		if v := getenv(name); v != "" {
			if err := dst.UnmarshalText([]byte(v)); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
	}

	if c.ImmichAPIKeyFile != "" {
		b, err := os.ReadFile(c.ImmichAPIKeyFile)
		if err != nil {
			return nil, fmt.Errorf("immich_api_key_file: %w", err)
		}
		c.ImmichAPIKey = strings.TrimSpace(string(b))
	}
	if c.PasswordFile != "" {
		b, err := os.ReadFile(c.PasswordFile)
		if err != nil {
			return nil, fmt.Errorf("password_file: %w", err)
		}
		v := strings.TrimSpace(string(b))
		if strings.HasPrefix(v, "$2") {
			c.PasswordHash = v
		} else {
			c.Password = v
		}
	}
	return &c, c.validate()
}

func (c *Config) validate() error {
	var errs []error
	if c.ImmichURL == "" {
		errs = append(errs, errors.New("immich_url / ISV_IMMICH_URL is required"))
	} else if u, err := url.Parse(c.ImmichURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, fmt.Errorf("immich_url %q is not an http(s) URL", c.ImmichURL))
	}
	if c.ImmichAPIKey == "" {
		errs = append(errs, errors.New("immich_api_key / ISV_IMMICH_API_KEY (or _FILE) is required"))
	}
	if strings.TrimSpace(c.Tag) == "" {
		errs = append(errs, errors.New("tag / ISV_TAG is required"))
	}
	if c.Password == "" && c.PasswordHash == "" {
		errs = append(errs, errors.New("password, password_hash or password_file is required"))
	}
	if c.Password != "" && c.PasswordHash != "" {
		errs = append(errs, errors.New("set only one of password and password_hash"))
	}
	if c.PasswordHash != "" && !strings.HasPrefix(c.PasswordHash, "$2") {
		errs = append(errs, errors.New("password_hash must be a bcrypt hash (see `immich-social-view hash-password`)"))
	}
	if c.SessionTTL.Duration <= 0 {
		errs = append(errs, errors.New("session_ttl must be positive"))
	}
	if c.ScopeCacheTTL.Duration < 0 {
		errs = append(errs, errors.New("scope_cache_ttl must not be negative"))
	}
	return errors.Join(errs...)
}
