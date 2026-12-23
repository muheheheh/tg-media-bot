package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	_ "github.com/glebarez/go-sqlite"
)

const (
	AccessModeOpen      = "open"
	AccessModeWhitelist = "whitelist"

	MinConcurrent  = 1
	MaxConcurrent  = 20
	MinCooldownSec = 0
	MaxCooldownSec = 60

	keyAccessMode      = "access_mode"
	keyAllowedUsers    = "allowed_users"
	keyMaxConcurrent   = "max_concurrent"
	keyUserCooldownSec = "user_cooldown_sec"
)

// Settings represents persisted runtime bot settings.
type Settings struct {
	AccessMode      string
	AllowedUsers    []int64
	MaxConcurrent   int
	UserCooldownSec int
}

// Store persists dynamic runtime settings and per-user language preferences in SQLite.
type Store struct {
	mu       sync.RWMutex
	db       *sql.DB
	settings Settings
	allowed  map[int64]struct{}
	langs    map[int64]string
}

// Open opens (or creates) the SQLite state database at path, applies WAL mode
// and busy_timeout, initializes schema, and loads or seeds runtime settings.
func Open(path string, defaults Settings) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("state database path is required")
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create state directory: %w", err)
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite state db: %w", err)
	}
	// SQLite handles concurrent writers cleanly with a single connection pool slot.
	db.SetMaxOpenConns(1)

	if err := initDB(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	s := &Store{
		db:      db,
		allowed: make(map[int64]struct{}),
		langs:   make(map[int64]string),
	}

	if err := s.loadOrSeedSettings(defaults); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.loadUserLangs(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func initDB(db *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return fmt.Errorf("apply sqlite pragma %q: %w", p, err)
		}
	}

	schema := `
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS user_langs (
	user_id INTEGER PRIMARY KEY,
	lang TEXT NOT NULL
);`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("create state schema: %w", err)
	}
	return nil
}

func (s *Store) loadOrSeedSettings(defaults Settings) error {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return fmt.Errorf("query settings: %w", err)
	}
	defer rows.Close()

	existing := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return fmt.Errorf("scan setting: %w", err)
		}
		existing[k] = v
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate settings: %w", err)
	}

	var resolved Settings

	if v, ok := existing[keyAllowedUsers]; ok {
		var users []int64
		if err := json.Unmarshal([]byte(v), &users); err != nil {
			return fmt.Errorf("decode allowed_users: %w", err)
		}
		resolved.AllowedUsers = dedupeSortedInt64(users)
	} else {
		resolved.AllowedUsers = dedupeSortedInt64(defaults.AllowedUsers)
		if err := s.upsertSettingLocked(keyAllowedUsers, encodeInt64Slice(resolved.AllowedUsers)); err != nil {
			return err
		}
	}

	if v, ok := existing[keyAccessMode]; ok && (v == AccessModeOpen || v == AccessModeWhitelist) {
		resolved.AccessMode = v
	} else {
		if defaults.AccessMode == AccessModeOpen || defaults.AccessMode == AccessModeWhitelist {
			resolved.AccessMode = defaults.AccessMode
		} else if len(defaults.AllowedUsers) > 0 {
			resolved.AccessMode = AccessModeWhitelist
		} else {
			resolved.AccessMode = AccessModeOpen
		}
		if err := s.upsertSettingLocked(keyAccessMode, resolved.AccessMode); err != nil {
			return err
		}
	}

	if v, ok := existing[keyMaxConcurrent]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("decode max_concurrent: %w", err)
		}
		resolved.MaxConcurrent = clampInt(n, MinConcurrent, MaxConcurrent)
	} else {
		resolved.MaxConcurrent = clampInt(defaults.MaxConcurrent, MinConcurrent, MaxConcurrent)
		if err := s.upsertSettingLocked(keyMaxConcurrent, strconv.Itoa(resolved.MaxConcurrent)); err != nil {
			return err
		}
	}

	if v, ok := existing[keyUserCooldownSec]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("decode user_cooldown_sec: %w", err)
		}
		resolved.UserCooldownSec = clampInt(n, MinCooldownSec, MaxCooldownSec)
	} else {
		resolved.UserCooldownSec = clampInt(defaults.UserCooldownSec, MinCooldownSec, MaxCooldownSec)
		if err := s.upsertSettingLocked(keyUserCooldownSec, strconv.Itoa(resolved.UserCooldownSec)); err != nil {
			return err
		}
	}

	s.settings = resolved
	s.rebuildAllowedMapLocked()
	return nil
}

func (s *Store) loadUserLangs() error {
	rows, err := s.db.Query(`SELECT user_id, lang FROM user_langs`)
	if err != nil {
		return fmt.Errorf("query user_langs: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var userID int64
		var lang string
		if err := rows.Scan(&userID, &lang); err != nil {
			return fmt.Errorf("scan user_lang: %w", err)
		}
		s.langs[userID] = lang
	}
	return rows.Err()
}

// Settings returns a snapshot copy of the current runtime settings.
func (s *Store) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSettings(s.settings)
}

// IsUserAllowed reports whether userID is allowed under the current access mode and whitelist.
func (s *Store) IsUserAllowed(userID int64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.settings.AccessMode == AccessModeOpen {
		return true
	}
	_, ok := s.allowed[userID]
	return ok
}

// SetAccessMode updates access_mode to "open" or "whitelist".
func (s *Store) SetAccessMode(mode string) (Settings, error) {
	if mode != AccessModeOpen && mode != AccessModeWhitelist {
		return Settings{}, fmt.Errorf("invalid access mode %q", mode)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.upsertSettingLocked(keyAccessMode, mode); err != nil {
		return Settings{}, err
	}
	s.settings.AccessMode = mode
	return cloneSettings(s.settings), nil
}

// ToggleAccessMode switches between "open" and "whitelist".
func (s *Store) ToggleAccessMode() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := AccessModeWhitelist
	if s.settings.AccessMode == AccessModeWhitelist {
		next = AccessModeOpen
	}
	if err := s.upsertSettingLocked(keyAccessMode, next); err != nil {
		return Settings{}, err
	}
	s.settings.AccessMode = next
	return cloneSettings(s.settings), nil
}

// AddAllowedUser adds userID to allowed_users. Returns added=false if already present.
func (s *Store) AddAllowedUser(userID int64) (Settings, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.allowed[userID]; exists {
		return cloneSettings(s.settings), false, nil
	}
	next := dedupeSortedInt64(append(append([]int64(nil), s.settings.AllowedUsers...), userID))
	if err := s.upsertSettingLocked(keyAllowedUsers, encodeInt64Slice(next)); err != nil {
		return Settings{}, false, err
	}
	s.settings.AllowedUsers = next
	s.rebuildAllowedMapLocked()
	return cloneSettings(s.settings), true, nil
}

// RemoveAllowedUser removes userID from allowed_users. Returns removed=false if not present.
func (s *Store) RemoveAllowedUser(userID int64) (Settings, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.allowed[userID]; !exists {
		return cloneSettings(s.settings), false, nil
	}
	next := make([]int64, 0, len(s.settings.AllowedUsers)-1)
	for _, id := range s.settings.AllowedUsers {
		if id != userID {
			next = append(next, id)
		}
	}
	if err := s.upsertSettingLocked(keyAllowedUsers, encodeInt64Slice(next)); err != nil {
		return Settings{}, false, err
	}
	s.settings.AllowedUsers = next
	s.rebuildAllowedMapLocked()
	return cloneSettings(s.settings), true, nil
}

// SetMaxConcurrent updates max_concurrent, clamped to [MinConcurrent, MaxConcurrent].
func (s *Store) SetMaxConcurrent(n int) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clamped := clampInt(n, MinConcurrent, MaxConcurrent)
	if err := s.upsertSettingLocked(keyMaxConcurrent, strconv.Itoa(clamped)); err != nil {
		return Settings{}, err
	}
	s.settings.MaxConcurrent = clamped
	return cloneSettings(s.settings), nil
}

// AdjustMaxConcurrent adds delta to max_concurrent, clamped to [MinConcurrent, MaxConcurrent].
func (s *Store) AdjustMaxConcurrent(delta int) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clamped := clampInt(s.settings.MaxConcurrent+delta, MinConcurrent, MaxConcurrent)
	if err := s.upsertSettingLocked(keyMaxConcurrent, strconv.Itoa(clamped)); err != nil {
		return Settings{}, err
	}
	s.settings.MaxConcurrent = clamped
	return cloneSettings(s.settings), nil
}

// SetUserCooldownSec updates user_cooldown_sec, clamped to [MinCooldownSec, MaxCooldownSec].
func (s *Store) SetUserCooldownSec(sec int) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clamped := clampInt(sec, MinCooldownSec, MaxCooldownSec)
	if err := s.upsertSettingLocked(keyUserCooldownSec, strconv.Itoa(clamped)); err != nil {
		return Settings{}, err
	}
	s.settings.UserCooldownSec = clamped
	return cloneSettings(s.settings), nil
}

// AdjustUserCooldownSec adds delta to user_cooldown_sec, clamped to [MinCooldownSec, MaxCooldownSec].
func (s *Store) AdjustUserCooldownSec(delta int) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clamped := clampInt(s.settings.UserCooldownSec+delta, MinCooldownSec, MaxCooldownSec)
	if err := s.upsertSettingLocked(keyUserCooldownSec, strconv.Itoa(clamped)); err != nil {
		return Settings{}, err
	}
	s.settings.UserCooldownSec = clamped
	return cloneSettings(s.settings), nil
}

// GetUserLang returns the stored language preference for userID, if set.
func (s *Store) GetUserLang(userID int64) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	lang, ok := s.langs[userID]
	return lang, ok
}

// SetUserLang persists the language preference for userID.
func (s *Store) SetUserLang(userID int64, lang string) error {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return errors.New("language must not be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO user_langs (user_id, lang) VALUES (?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET lang = excluded.lang`,
		userID, lang,
	)
	if err != nil {
		return fmt.Errorf("upsert user_lang: %w", err)
	}
	s.langs[userID] = lang
	return nil
}

func (s *Store) upsertSettingLocked(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("upsert setting %q: %w", key, err)
	}
	return nil
}

func (s *Store) rebuildAllowedMapLocked() {
	m := make(map[int64]struct{}, len(s.settings.AllowedUsers))
	for _, id := range s.settings.AllowedUsers {
		m[id] = struct{}{}
	}
	s.allowed = m
}

func cloneSettings(in Settings) Settings {
	out := in
	if len(in.AllowedUsers) > 0 {
		out.AllowedUsers = append([]int64(nil), in.AllowedUsers...)
	} else {
		out.AllowedUsers = nil
	}
	return out
}

func encodeInt64Slice(in []int64) string {
	if in == nil {
		in = []int64{}
	}
	data, _ := json.Marshal(in)
	return string(data)
}

func dedupeSortedInt64(in []int64) []int64 {
	if len(in) == 0 {
		return nil
	}
	cp := append([]int64(nil), in...)
	slices.Sort(cp)
	out := make([]int64, 0, len(cp))
	for _, v := range cp {
		if len(out) == 0 || out[len(out)-1] != v {
			out = append(out, v)
		}
	}
	return out
}

func clampInt(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}
