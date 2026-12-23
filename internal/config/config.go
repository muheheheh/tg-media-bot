package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

const (
	DefaultSessionPath    = "data/session.db"
	DefaultLogLevel       = "info"
	DefaultTempDir        = "data/tmp"
	DefaultMaxConcurrent  = 3
	DefaultUserCooldown   = 5
	DefaultTaskTimeoutSec = 300
	DefaultMaxFileSizeMB  = 500
)

// Config holds all runtime settings for tg-media-bot.
type Config struct {
	Telegram TelegramConfig `toml:"telegram"`
	Access   AccessConfig   `toml:"access"`
	Proxy    ProxyConfig    `toml:"proxy"`
	Runtime  RuntimeConfig  `toml:"runtime"`
}

// TelegramConfig holds MTProto and Bot API credentials.
type TelegramConfig struct {
	AppID       int    `toml:"app_id"`
	AppHash     string `toml:"app_hash"`
	BotToken    string `toml:"bot_token"`
	SessionPath string `toml:"session_path"`
}

// AccessConfig controls who may use or administer the bot.
type AccessConfig struct {
	AllowedUsers []int64 `toml:"allowed_users"`
	AdminUsers   []int64 `toml:"admin_users"`
}

// ProxyConfig configures an optional outbound HTTP/SOCKS5 proxy.
type ProxyConfig struct {
	URL string `toml:"url"`
}

// RuntimeConfig configures concurrency, limits, logging, state storage, and temporary storage.
type RuntimeConfig struct {
	LogLevel        string `toml:"log_level"`
	TempDir         string `toml:"temp_dir"`
	StatePath       string `toml:"state_path"`
	MaxConcurrent   int    `toml:"max_concurrent"`
	UserCooldownSec int    `toml:"user_cooldown_sec"`
	TaskTimeoutSec  int    `toml:"task_timeout_sec"`
	MaxFileSizeMB   int64  `toml:"max_file_size_mb"`
}

// Default returns a Config populated with safe defaults.
func Default() *Config {
	return &Config{
		Telegram: TelegramConfig{
			SessionPath: DefaultSessionPath,
		},
		Runtime: RuntimeConfig{
			LogLevel:        DefaultLogLevel,
			TempDir:         DefaultTempDir,
			MaxConcurrent:   DefaultMaxConcurrent,
			UserCooldownSec: DefaultUserCooldown,
			TaskTimeoutSec:  DefaultTaskTimeoutSec,
			MaxFileSizeMB:   DefaultMaxFileSizeMB,
		},
	}
}

// Load reads configuration from a TOML file (if path is non-empty and exists)
// and overlays environment variables.
func Load(path string) (*Config, error) {
	cfg := Default()

	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("read config %q: %w", path, err)
			}
		} else {
			if err := toml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parse config %q: %w", path, err)
			}
		}
	}

	if err := applyEnv(cfg); err != nil {
		return nil, err
	}

	applyDefaults(cfg)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) error {
	if v := strings.TrimSpace(os.Getenv("APP_ID")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid APP_ID %q: %w", v, err)
		}
		cfg.Telegram.AppID = n
	}
	if v := strings.TrimSpace(os.Getenv("APP_HASH")); v != "" {
		cfg.Telegram.AppHash = v
	}
	if v := strings.TrimSpace(os.Getenv("BOT_TOKEN")); v != "" {
		cfg.Telegram.BotToken = v
	}
	if v := strings.TrimSpace(os.Getenv("SESSION_PATH")); v != "" {
		cfg.Telegram.SessionPath = v
	}
	if v, ok := os.LookupEnv("ALLOWED_USERS"); ok {
		users, err := parseInt64List(v)
		if err != nil {
			return fmt.Errorf("invalid ALLOWED_USERS %q: %w", v, err)
		}
		cfg.Access.AllowedUsers = users
	}
	if v, ok := os.LookupEnv("ADMIN_USERS"); ok {
		admins, err := parseInt64List(v)
		if err != nil {
			return fmt.Errorf("invalid ADMIN_USERS %q: %w", v, err)
		}
		cfg.Access.AdminUsers = admins
	}
	if v := strings.TrimSpace(os.Getenv("PROXY")); v != "" {
		cfg.Proxy.URL = v
	} else if v := strings.TrimSpace(os.Getenv("PROXY_URL")); v != "" {
		cfg.Proxy.URL = v
	}
	if v := strings.TrimSpace(os.Getenv("LOG_LEVEL")); v != "" {
		cfg.Runtime.LogLevel = v
	}
	if v := strings.TrimSpace(os.Getenv("TEMP_DIR")); v != "" {
		cfg.Runtime.TempDir = v
	}
	if v := strings.TrimSpace(os.Getenv("STATE_PATH")); v != "" {
		cfg.Runtime.StatePath = v
	}
	if v := strings.TrimSpace(os.Getenv("MAX_CONCURRENT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid MAX_CONCURRENT %q: %w", v, err)
		}
		cfg.Runtime.MaxConcurrent = n
	}
	if v := strings.TrimSpace(os.Getenv("USER_COOLDOWN_SEC")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid USER_COOLDOWN_SEC %q: %w", v, err)
		}
		cfg.Runtime.UserCooldownSec = n
	}
	if v := strings.TrimSpace(os.Getenv("TASK_TIMEOUT_SEC")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid TASK_TIMEOUT_SEC %q: %w", v, err)
		}
		cfg.Runtime.TaskTimeoutSec = n
	}
	if v := strings.TrimSpace(os.Getenv("MAX_FILE_SIZE_MB")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid MAX_FILE_SIZE_MB %q: %w", v, err)
		}
		cfg.Runtime.MaxFileSizeMB = n
	}
	return nil
}

func applyDefaults(cfg *Config) {
	if strings.TrimSpace(cfg.Telegram.SessionPath) == "" {
		cfg.Telegram.SessionPath = DefaultSessionPath
	}
	if strings.TrimSpace(cfg.Runtime.LogLevel) == "" {
		cfg.Runtime.LogLevel = DefaultLogLevel
	}
	if strings.TrimSpace(cfg.Runtime.TempDir) == "" {
		cfg.Runtime.TempDir = DefaultTempDir
	}
	if strings.TrimSpace(cfg.Runtime.StatePath) == "" {
		cfg.Runtime.StatePath = filepath.Join(filepath.Dir(cfg.Telegram.SessionPath), "state.db")
	}
	if cfg.Runtime.MaxConcurrent <= 0 {
		cfg.Runtime.MaxConcurrent = DefaultMaxConcurrent
	}
	if cfg.Runtime.UserCooldownSec < 0 {
		cfg.Runtime.UserCooldownSec = DefaultUserCooldown
	}
	if cfg.Runtime.TaskTimeoutSec <= 0 {
		cfg.Runtime.TaskTimeoutSec = DefaultTaskTimeoutSec
	}
	if cfg.Runtime.MaxFileSizeMB <= 0 {
		cfg.Runtime.MaxFileSizeMB = DefaultMaxFileSizeMB
	}
}

// Validate checks required fields and bounds.
func (c *Config) Validate() error {
	if c.Telegram.AppID <= 0 {
		return errors.New("telegram.app_id must be a positive integer")
	}
	if strings.TrimSpace(c.Telegram.AppHash) == "" {
		return errors.New("telegram.app_hash is required")
	}
	if strings.TrimSpace(c.Telegram.BotToken) == "" {
		return errors.New("telegram.bot_token is required")
	}
	return nil
}

// IsOpenMode reports whether the bot allows any Telegram user.
func (c *Config) IsOpenMode() bool {
	return len(c.Access.AllowedUsers) == 0
}

// IsAdmin reports whether a Telegram user ID is configured as an administrator.
func (c *Config) IsAdmin(userID int64) bool {
	if c == nil {
		return false
	}
	for _, id := range c.Access.AdminUsers {
		if id == userID {
			return true
		}
	}
	return false
}

// IsUserAllowed checks whether a Telegram user ID is permitted.
func (c *Config) IsUserAllowed(userID int64) bool {
	if c.IsAdmin(userID) || c.IsOpenMode() {
		return true
	}
	for _, id := range c.Access.AllowedUsers {
		if id == userID {
			return true
		}
	}
	return false
}

// UserCooldown returns the per-user cooldown duration.
func (c *Config) UserCooldown() time.Duration {
	return time.Duration(c.Runtime.UserCooldownSec) * time.Second
}

// TaskTimeout returns the maximum duration allowed per task.
func (c *Config) TaskTimeout() time.Duration {
	return time.Duration(c.Runtime.TaskTimeoutSec) * time.Second
}

// MaxFileSizeBytes returns the single-file download limit in bytes.
func (c *Config) MaxFileSizeBytes() int64 {
	return c.Runtime.MaxFileSizeMB * 1024 * 1024
}

func parseInt64List(raw string) ([]int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]int64, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}
