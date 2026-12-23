package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFromTOMLAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	content := `
[telegram]
app_id = 1001
app_hash = "hash_from_file"
bot_token = "token_from_file"
session_path = "custom/session.db"

[access]
allowed_users = [111, 222]
admin_users = [777]

[proxy]
url = "http://127.0.0.1:7890"

[runtime]
log_level = "debug"
temp_dir = "custom/tmp"
state_path = "custom/state.db"
max_concurrent = 5
user_cooldown_sec = 10
task_timeout_sec = 120
max_file_size_mb = 250
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	t.Setenv("BOT_TOKEN", "token_from_env")
	t.Setenv("LOG_LEVEL", "warn")
	t.Setenv("PROXY", "socks5://127.0.0.1:1080")
	t.Setenv("ALLOWED_USERS", "333, 444")
	t.Setenv("ADMIN_USERS", "888, 999")
	t.Setenv("STATE_PATH", "env/state.db")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.Telegram.AppID != 1001 {
		t.Errorf("AppID = %d, want 1001", cfg.Telegram.AppID)
	}
	if cfg.Telegram.AppHash != "hash_from_file" {
		t.Errorf("AppHash = %q, want hash_from_file", cfg.Telegram.AppHash)
	}
	if cfg.Telegram.BotToken != "token_from_env" {
		t.Errorf("BotToken = %q, want token_from_env", cfg.Telegram.BotToken)
	}
	if cfg.Runtime.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want warn", cfg.Runtime.LogLevel)
	}
	if cfg.Proxy.URL != "socks5://127.0.0.1:1080" {
		t.Errorf("Proxy.URL = %q, want socks5://127.0.0.1:1080", cfg.Proxy.URL)
	}
	if len(cfg.Access.AllowedUsers) != 2 || cfg.Access.AllowedUsers[0] != 333 || cfg.Access.AllowedUsers[1] != 444 {
		t.Errorf("AllowedUsers = %v, want [333 444]", cfg.Access.AllowedUsers)
	}
	if cfg.IsOpenMode() {
		t.Errorf("IsOpenMode = true, want false")
	}
	if !cfg.IsUserAllowed(333) || cfg.IsUserAllowed(111) {
		t.Errorf("IsUserAllowed unexpected result")
	}
	if !cfg.IsAdmin(888) || !cfg.IsAdmin(999) || cfg.IsAdmin(777) {
		t.Errorf("IsAdmin unexpected result: %v", cfg.Access.AdminUsers)
	}
	if !cfg.IsUserAllowed(888) {
		t.Errorf("admins should always be allowed")
	}
	if cfg.Runtime.StatePath != "env/state.db" {
		t.Errorf("StatePath = %q, want env/state.db", cfg.Runtime.StatePath)
	}
	if cfg.MaxFileSizeBytes() != 250*1024*1024 {
		t.Errorf("MaxFileSizeBytes = %d, want %d", cfg.MaxFileSizeBytes(), 250*1024*1024)
	}
}

func TestLoadEnvOnlyOpenMode(t *testing.T) {
	t.Setenv("APP_ID", "2002")
	t.Setenv("APP_HASH", "env_hash")
	t.Setenv("BOT_TOKEN", "env_token")
	t.Setenv("ADMIN_USERS", "42")

	cfg, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatalf("Load env-only failed: %v", err)
	}
	if !cfg.IsOpenMode() {
		t.Errorf("expected open mode when allowed_users is empty")
	}
	if !cfg.IsUserAllowed(123456) {
		t.Errorf("open mode should allow any user")
	}
	if !cfg.IsAdmin(42) || cfg.IsAdmin(99) {
		t.Errorf("IsAdmin env-only unexpected result")
	}
	if cfg.Runtime.StatePath != filepath.Join("data", "state.db") {
		t.Errorf("StatePath = %q, want %q", cfg.Runtime.StatePath, filepath.Join("data", "state.db"))
	}
	if cfg.Runtime.MaxConcurrent != DefaultMaxConcurrent {
		t.Errorf("MaxConcurrent = %d, want %d", cfg.Runtime.MaxConcurrent, DefaultMaxConcurrent)
	}
	if cfg.Runtime.MaxFileSizeMB != DefaultMaxFileSizeMB {
		t.Errorf("MaxFileSizeMB = %d, want %d", cfg.Runtime.MaxFileSizeMB, DefaultMaxFileSizeMB)
	}
}

func TestLoadValidationError(t *testing.T) {
	t.Setenv("APP_ID", "")
	t.Setenv("APP_HASH", "")
	t.Setenv("BOT_TOKEN", "")

	if _, err := Load(""); err == nil {
		t.Fatal("expected validation error when credentials are missing")
	}
}
