// Package config loads and validates DuoDB configuration.
//
// Settings are resolved in three layers, each overriding the previous one:
// built-in defaults, a TOML file, then DUODB_* environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// SyncMode controls when the write-ahead log is flushed to disk.
type SyncMode string

const (
	SyncAlways SyncMode = "always" // fsync on every commit (safest)
	SyncBatch  SyncMode = "batch"  // fsync on a timer, see SyncIntervalMs
	SyncOff    SyncMode = "off"    // leave it to the OS (fastest, can lose recent commits on power loss)
)

// Config is the full configuration of a DuoDB instance.
type Config struct {
	Storage     Storage                     `toml:"storage"`
	Server      Server                      `toml:"server"`
	Log         Log                         `toml:"log"`
	Features    Features                    `toml:"features"`
	Collections map[string]CollectionConfig `toml:"collections"`
}

// Storage settings.
type Storage struct {
	Dir               string   `toml:"dir"`
	InMemory          bool     `toml:"in_memory"`
	Sync              SyncMode `toml:"sync"`
	SyncIntervalMs    int      `toml:"sync_interval_ms"`
	CompactAfterBytes int64    `toml:"compact_after_bytes"`
	CacheMB           int      `toml:"cache_mb"`
}

// Server settings. Each API can be switched on or off.
type Server struct {
	MySQL APIConfig `toml:"mysql"`
	HTTP  APIConfig `toml:"http"`
}

// APIConfig is a single network listener.
type APIConfig struct {
	Enabled bool   `toml:"enabled"`
	Addr    string `toml:"addr"`
	// AuthToken, when set, must be sent by clients as "Authorization: Bearer <token>".
	AuthToken string `toml:"auth_token"`
	// User and Password are the MySQL login. With no password, any login
	// is accepted, so then only bind to 127.0.0.1.
	User     string `toml:"user"`
	Password string `toml:"password"`
}

// Features switches optional parts of the HTTP server on or off.
type Features struct {
	// AdminPanel serves the web admin panel at /admin on the HTTP address.
	AdminPanel bool `toml:"admin_panel"`
	// Import allows importing from MySQL/MariaDB, PostgreSQL and MongoDB over
	// the API. The server then connects to whatever address the caller gives.
	Import bool `toml:"import"`
}

// Log settings.
type Log struct {
	Level string `toml:"level"`
}

// CollectionConfig holds per-collection overrides.
type CollectionConfig struct {
	DefaultTTLSeconds int64    `toml:"default_ttl_seconds"`
	Indexes           []string `toml:"indexes"`
}

// Default returns a configuration that works with no file at all.
func Default() Config {
	return Config{
		Storage: Storage{
			Dir:               "./data",
			Sync:              SyncAlways,
			SyncIntervalMs:    100,
			CompactAfterBytes: 64 << 20,
			CacheMB:           64,
		},
		Server: Server{
			MySQL: APIConfig{Enabled: true, Addr: "127.0.0.1:3306", User: "root"},
			HTTP:  APIConfig{Enabled: true, Addr: "127.0.0.1:8090"},
		},
		Log:         Log{Level: "info"},
		Features:    Features{AdminPanel: true, Import: true},
		Collections: map[string]CollectionConfig{},
	}
}

// Load reads defaults, then the TOML file at path (if path is not empty),
// then environment overrides, and validates the result.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		md, err := toml.DecodeFile(path, &cfg)
		if err != nil {
			return cfg, fmt.Errorf("config: %w", err)
		}
		if undec := md.Undecoded(); len(undec) > 0 {
			keys := make([]string, len(undec))
			for i, k := range undec {
				keys[i] = k.String()
			}
			return cfg, fmt.Errorf("config: unknown keys: %s", strings.Join(keys, ", "))
		}
	}
	if err := applyEnv(&cfg, os.LookupEnv); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}

func applyEnv(cfg *Config, lookup func(string) (string, bool)) error {
	str := func(name string, dst *string) {
		if v, ok := lookup(name); ok {
			*dst = v
		}
	}
	boolean := func(name string, dst *bool) error {
		if v, ok := lookup(name); ok {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return fmt.Errorf("config: %s: %w", name, err)
			}
			*dst = b
		}
		return nil
	}
	str("DUODB_STORAGE_DIR", &cfg.Storage.Dir)
	if v, ok := lookup("DUODB_STORAGE_SYNC"); ok {
		cfg.Storage.Sync = SyncMode(v)
	}
	str("DUODB_MYSQL_ADDR", &cfg.Server.MySQL.Addr)
	str("DUODB_MYSQL_USER", &cfg.Server.MySQL.User)
	str("DUODB_MYSQL_PASSWORD", &cfg.Server.MySQL.Password)
	str("DUODB_HTTP_ADDR", &cfg.Server.HTTP.Addr)
	str("DUODB_LOG_LEVEL", &cfg.Log.Level)
	str("DUODB_HTTP_AUTH_TOKEN", &cfg.Server.HTTP.AuthToken)
	if err := boolean("DUODB_STORAGE_IN_MEMORY", &cfg.Storage.InMemory); err != nil {
		return err
	}
	if err := boolean("DUODB_MYSQL_ENABLED", &cfg.Server.MySQL.Enabled); err != nil {
		return err
	}
	if err := boolean("DUODB_ADMIN_PANEL", &cfg.Features.AdminPanel); err != nil {
		return err
	}
	if err := boolean("DUODB_IMPORT", &cfg.Features.Import); err != nil {
		return err
	}
	return boolean("DUODB_HTTP_ENABLED", &cfg.Server.HTTP.Enabled)
}

// Validate reports the first invalid setting it finds.
func (c Config) Validate() error {
	switch c.Storage.Sync {
	case SyncAlways, SyncBatch, SyncOff:
	default:
		return fmt.Errorf("config: storage.sync must be always, batch or off, got %q", c.Storage.Sync)
	}
	if !c.Storage.InMemory && c.Storage.Dir == "" {
		return fmt.Errorf("config: storage.dir is required unless storage.in_memory is true")
	}
	if c.Storage.Sync == SyncBatch && c.Storage.SyncIntervalMs <= 0 {
		return fmt.Errorf("config: storage.sync_interval_ms must be > 0 when sync = \"batch\"")
	}
	if c.Storage.CompactAfterBytes < 0 {
		return fmt.Errorf("config: storage.compact_after_bytes must be >= 0")
	}
	if c.Storage.CacheMB < 0 {
		return fmt.Errorf("config: storage.cache_mb must be >= 0")
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("config: log.level must be debug, info, warn or error, got %q", c.Log.Level)
	}
	for name, cc := range c.Collections {
		if cc.DefaultTTLSeconds < 0 {
			return fmt.Errorf("config: collections.%s.default_ttl_seconds must be >= 0", name)
		}
	}
	return nil
}
