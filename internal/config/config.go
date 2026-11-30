// Package config loads settings with the precedence
//
//	command-line option > environment variable > configuration file > default
//
// The configuration file is TOML. Secrets are never inline: the Immich API
// key and the login password are read from files named by *_file keys.
//
// The application directory is $IMMICH_SOCIAL_VIEW_APP_DIR (default: the
// current directory). It holds the default config.toml and the database, and
// relative paths are resolved against it.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	EnvAppDir       = "IMMICH_SOCIAL_VIEW_APP_DIR"
	DefaultFileName = "config.toml"
)

type Config struct {
	Listen       string      `toml:"listen"`
	Database     string      `toml:"database"`
	LogLevel     string      `toml:"log_level"`
	CookieSecure bool        `toml:"cookie_secure"`
	SessionTTL   Duration    `toml:"session_ttl"`
	Backend      BackendConf `toml:"backend"`
	Auth         AuthConf    `toml:"auth"`

	// Resolved at load time, not configurable in the file.
	AppDir       string     `toml:"-"`
	File         string     `toml:"-"` // config file actually read, if any
	ImmichAPIKey string     `toml:"-"` // contents of backend.immich.api_key_file
	Password     string     `toml:"-"` // plain password from auth.password_file, or
	PasswordHash string     `toml:"-"` // bcrypt hash from auth.password_file
	Level        slog.Level `toml:"-"`
}

type BackendConf struct {
	Default string     `toml:"default"`
	Immich  ImmichConf `toml:"immich"`
	Local   LocalConf  `toml:"local"`
}

type LocalConf struct {
	Directory string `toml:"directory"`
}

type ImmichConf struct {
	URL        string `toml:"url"`
	APIKeyFile string `toml:"api_key_file"`
	// Tag selects the media in scope: a tag UUID, its full path value
	// (e.g. "social/public") or, if unambiguous, its leaf name.
	Tag           string   `toml:"tag"`
	ScopeCacheTTL Duration `toml:"scope_cache_ttl"`
}

type AuthConf struct {
	// PasswordFile holds either a bcrypt hash (recommended, see
	// `immich-social-view hash-password`) or the plain password.
	PasswordFile string `toml:"password_file"`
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

func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

func Defaults() Config {
	return Config{
		Listen:     "127.0.0.1:8080",
		Database:   "immich-social-view.db",
		LogLevel:   "info",
		SessionTTL: Duration{30 * 24 * time.Hour},
		Backend:    BackendConf{Immich: ImmichConf{ScopeCacheTTL: Duration{60 * time.Second}}},
	}
}

// Field describes one overridable setting: its config key path, the
// environment variable and the command-line flag that override it.
type Field struct {
	Key   string // TOML key path, also used in error messages
	Env   string
	Flag  string
	Usage string
	Bool  bool
	set   func(c *Config, v string) error
}

func str(dst func(*Config) *string) func(*Config, string) error {
	return func(c *Config, v string) error { *dst(c) = v; return nil }
}

func dur(dst func(*Config) *Duration) func(*Config, string) error {
	return func(c *Config, v string) error { return dst(c).UnmarshalText([]byte(v)) }
}

// Fields lists every setting that can come from the environment or a flag.
var Fields = []Field{
	{Key: "listen", Env: "IMMICH_SOCIAL_VIEW_LISTEN", Flag: "listen", Usage: "HTTP listen address",
		set: str(func(c *Config) *string { return &c.Listen })},
	{Key: "database", Env: "IMMICH_SOCIAL_VIEW_DATABASE", Flag: "database", Usage: "SQLite database path",
		set: str(func(c *Config) *string { return &c.Database })},
	{Key: "log_level", Env: "LOG_LEVEL", Flag: "log-level", Usage: "log level: debug, info, warn, error",
		set: str(func(c *Config) *string { return &c.LogLevel })},
	{Key: "cookie_secure", Env: "IMMICH_SOCIAL_VIEW_COOKIE_SECURE", Flag: "cookie-secure", Bool: true,
		Usage: "mark the session cookie Secure (when served over HTTPS)",
		set: func(c *Config, v string) error {
			b, err := strconv.ParseBool(v)
			c.CookieSecure = b
			return err
		}},
	{Key: "session_ttl", Env: "IMMICH_SOCIAL_VIEW_SESSION_TTL", Flag: "session-ttl", Usage: "login lifetime, e.g. 720h",
		set: dur(func(c *Config) *Duration { return &c.SessionTTL })},
	{Key: "backend.default", Env: "IMMICH_SOCIAL_VIEW_BACKEND", Flag: "backend", Usage: "default media source: immich or local",
		set: str(func(c *Config) *string { return &c.Backend.Default })},
	{Key: "backend.local.directory", Env: "IMMICH_SOCIAL_VIEW_LOCAL_DIRECTORY", Flag: "local-directory", Usage: "directory containing local photos and videos",
		set: str(func(c *Config) *string { return &c.Backend.Local.Directory })},
	{Key: "backend.immich.url", Env: "IMMICH_SOCIAL_VIEW_IMMICH_URL", Flag: "immich-url", Usage: "Immich base URL",
		set: str(func(c *Config) *string { return &c.Backend.Immich.URL })},
	{Key: "backend.immich.api_key_file", Env: "IMMICH_SOCIAL_VIEW_IMMICH_API_KEY_FILE", Flag: "immich-api-key-file", Usage: "file containing the Immich API key",
		set: str(func(c *Config) *string { return &c.Backend.Immich.APIKeyFile })},
	{Key: "backend.immich.tag", Env: "IMMICH_SOCIAL_VIEW_IMMICH_TAG", Flag: "immich-tag", Usage: "Immich tag (id, full path or unique name)",
		set: str(func(c *Config) *string { return &c.Backend.Immich.Tag })},
	{Key: "backend.immich.scope_cache_ttl", Env: "IMMICH_SOCIAL_VIEW_SCOPE_CACHE_TTL", Flag: "scope-cache-ttl", Usage: "how long an asset's tag check is cached",
		set: dur(func(c *Config) *Duration { return &c.Backend.Immich.ScopeCacheTTL })},
	{Key: "auth.password_file", Env: "IMMICH_SOCIAL_VIEW_PASSWORD_FILE", Flag: "password-file", Usage: "file containing the bcrypt hash (or plain) login password",
		set: str(func(c *Config) *string { return &c.Auth.PasswordFile })},
}

type Options struct {
	// ConfigPath is the --config value; "" means use <app dir>/config.toml
	// if it exists. An explicit path that cannot be read is an error.
	ConfigPath string
	// Flags maps Field.Flag to values for flags set on the command line.
	Flags  map[string]string
	Getenv func(string) string
}

// Load reads and validates the configuration.
func Load(o Options) (*Config, error) {
	getenv := o.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	c := Defaults()
	c.AppDir = getenv(EnvAppDir)
	if c.AppDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		c.AppDir = wd
	}

	path := o.ConfigPath
	if path == "" {
		p := filepath.Join(c.AppDir, DefaultFileName)
		if _, err := os.Stat(p); err == nil {
			path = p
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("config file %s: %w", p, err)
		}
	}
	var immichConfigured, localConfigured bool
	if path != "" {
		file := struct {
			*Config
			Immich ImmichConf `toml:"immich"` // legacy table
		}{Config: &c, Immich: c.Backend.Immich}
		md, err := toml.DecodeFile(path, &file)
		if err != nil {
			return nil, fmt.Errorf("config file %s: %w", path, err)
		}
		c.File = path
		if und := md.Undecoded(); len(und) > 0 {
			keys := make([]string, len(und))
			for i, k := range und {
				keys[i] = k.String()
			}
			return nil, fmt.Errorf("config file %s: unknown keys: %s", path, strings.Join(keys, ", "))
		}
		immichConfigured = md.IsDefined("backend", "immich")
		localConfigured = md.IsDefined("backend", "local")
		if md.IsDefined("immich") {
			if immichConfigured {
				return nil, fmt.Errorf("config file %s: use only one of [immich] and [backend.immich]", path)
			}
			c.Backend.Immich = file.Immich
			immichConfigured = true
		}
	}

	var errs []error
	for _, f := range Fields {
		if v := getenv(f.Env); v != "" {
			immichConfigured = immichConfigured || strings.HasPrefix(f.Key, "backend.immich.")
			localConfigured = localConfigured || strings.HasPrefix(f.Key, "backend.local.")
			if err := f.set(&c, v); err != nil {
				errs = append(errs, fmt.Errorf("%s (from %s): %w", f.Key, f.Env, err))
			}
		}
	}
	for _, f := range Fields {
		if v, ok := o.Flags[f.Flag]; ok {
			immichConfigured = immichConfigured || strings.HasPrefix(f.Key, "backend.immich.")
			localConfigured = localConfigured || strings.HasPrefix(f.Key, "backend.local.")
			if err := f.set(&c, v); err != nil {
				errs = append(errs, fmt.Errorf("%s (from --%s): %w", f.Key, f.Flag, err))
			}
		}
	}
	errs = append(errs, c.resolveAndValidate(immichConfigured, localConfigured)...)
	if len(errs) > 0 {
		return &c, errors.Join(errs...)
	}
	return &c, nil
}

func (c *Config) abs(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.AppDir, p)
}

// readSecret reads a *_file value, trimming whitespace; missing or empty
// files are errors.
func readSecret(key, path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("%s: file %s is empty", key, path)
	}
	return v, nil
}

func (c *Config) resolveAndValidate(immichConfigured, localConfigured bool) []error {
	var errs []error
	bad := func(key, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: "+format, append([]any{key}, args...)...))
	}

	c.Database = c.abs(c.Database)
	c.Auth.PasswordFile = c.abs(c.Auth.PasswordFile)

	if c.Listen == "" {
		bad("listen", "must not be empty")
	}
	if c.Database == "" {
		bad("database", "must not be empty")
	}
	if lv, err := ParseLevel(c.LogLevel); err != nil {
		bad("log_level", "%v", err)
	} else {
		c.Level = lv
	}
	if c.SessionTTL.Duration <= 0 {
		bad("session_ttl", "must be positive")
	}
	if c.Backend.Default == "" {
		if immichConfigured {
			c.Backend.Default = "immich"
		} else if localConfigured {
			c.Backend.Default = "local"
		}
	}
	switch c.Backend.Default {
	case "immich":
		immichConfigured = true
	case "local":
		localConfigured = true
	case "":
	default:
		bad("backend.default", "must be immich or local")
	}
	if immichConfigured {
		im := &c.Backend.Immich
		im.APIKeyFile = c.abs(im.APIKeyFile)
		if im.URL == "" {
			bad("backend.immich.url", "is required")
		} else if u, err := url.Parse(im.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			bad("backend.immich.url", "%q is not an http(s) URL", im.URL)
		}
		if strings.TrimSpace(im.Tag) == "" {
			bad("backend.immich.tag", "is required")
		}
		if im.ScopeCacheTTL.Duration < 0 {
			bad("backend.immich.scope_cache_ttl", "must not be negative")
		}
		if im.APIKeyFile == "" {
			bad("backend.immich.api_key_file", "is required")
		} else if v, err := readSecret("backend.immich.api_key_file", im.APIKeyFile); err != nil {
			errs = append(errs, err)
		} else {
			c.ImmichAPIKey = v
		}
	}
	if localConfigured {
		const key = "backend.local.directory"
		c.Backend.Local.Directory = c.abs(c.Backend.Local.Directory)
		if dir := c.Backend.Local.Directory; dir == "" {
			bad(key, "is required")
		} else if info, err := os.Stat(dir); err != nil {
			bad(key, "%v", err)
		} else if !info.IsDir() {
			bad(key, "%q is not a directory", dir)
		}
	}
	if c.Auth.PasswordFile == "" {
		bad("auth.password_file", "is required")
	} else if v, err := readSecret("auth.password_file", c.Auth.PasswordFile); err != nil {
		errs = append(errs, err)
	} else if strings.HasPrefix(v, "$2") {
		if len(v) != 60 {
			bad("auth.password_file", "looks like a bcrypt hash but is malformed")
		}
		c.PasswordHash = v
	} else {
		c.Password = v
	}
	return errs
}

// ParseLevel maps a level name to slog.Level.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("unknown level %q (want debug, info, warn or error)", s)
}
