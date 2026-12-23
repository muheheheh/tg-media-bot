package store

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestStoreSeedFromConfigAndPersistAcrossRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")

	// First startup with non-empty AllowedUsers -> seeds whitelist mode.
	st, err := Open(dbPath, Settings{
		AllowedUsers:    []int64{200, 100, 200},
		MaxConcurrent:   4,
		UserCooldownSec: 10,
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	got := st.Settings()
	if got.AccessMode != AccessModeWhitelist {
		t.Errorf("AccessMode = %q, want %q", got.AccessMode, AccessModeWhitelist)
	}
	if !slices.Equal(got.AllowedUsers, []int64{100, 200}) {
		t.Errorf("AllowedUsers = %v, want [100 200]", got.AllowedUsers)
	}
	if got.MaxConcurrent != 4 || got.UserCooldownSec != 10 {
		t.Errorf("limits = (%d, %d), want (4, 10)", got.MaxConcurrent, got.UserCooldownSec)
	}
	if !st.IsUserAllowed(100) || st.IsUserAllowed(999) {
		t.Errorf("IsUserAllowed unexpected in whitelist mode")
	}

	// Mutate settings and user languages.
	if _, err := st.ToggleAccessMode(); err != nil {
		t.Fatalf("ToggleAccessMode failed: %v", err)
	}
	if !st.IsUserAllowed(999) {
		t.Errorf("open mode should allow any user")
	}
	if _, added, err := st.AddAllowedUser(300); err != nil || !added {
		t.Fatalf("AddAllowedUser(300) = (added=%v, err=%v), want (true, nil)", added, err)
	}
	if _, added, err := st.AddAllowedUser(300); err != nil || added {
		t.Fatalf("duplicate AddAllowedUser(300) = (added=%v, err=%v), want (false, nil)", added, err)
	}
	if _, removed, err := st.RemoveAllowedUser(100); err != nil || !removed {
		t.Fatalf("RemoveAllowedUser(100) = (removed=%v, err=%v), want (true, nil)", removed, err)
	}
	if _, err := st.AdjustMaxConcurrent(50); err != nil {
		t.Fatalf("AdjustMaxConcurrent failed: %v", err)
	}
	if _, err := st.AdjustUserCooldownSec(-100); err != nil {
		t.Fatalf("AdjustUserCooldownSec failed: %v", err)
	}
	if err := st.SetUserLang(100, "zh-TW"); err != nil {
		t.Fatalf("SetUserLang failed: %v", err)
	}
	if err := st.SetUserLang(200, "en"); err != nil {
		t.Fatalf("SetUserLang failed: %v", err)
	}

	if err := st.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Reopen with completely different config defaults; SQLite values must win.
	reopened, err := Open(dbPath, Settings{
		AllowedUsers:    []int64{999},
		MaxConcurrent:   1,
		UserCooldownSec: 30,
	})
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer reopened.Close()

	after := reopened.Settings()
	if after.AccessMode != AccessModeOpen {
		t.Errorf("reopened AccessMode = %q, want %q", after.AccessMode, AccessModeOpen)
	}
	if !slices.Equal(after.AllowedUsers, []int64{200, 300}) {
		t.Errorf("reopened AllowedUsers = %v, want [200 300]", after.AllowedUsers)
	}
	if after.MaxConcurrent != MaxConcurrent {
		t.Errorf("reopened MaxConcurrent = %d, want clamped %d", after.MaxConcurrent, MaxConcurrent)
	}
	if after.UserCooldownSec != MinCooldownSec {
		t.Errorf("reopened UserCooldownSec = %d, want clamped %d", after.UserCooldownSec, MinCooldownSec)
	}

	if lang, ok := reopened.GetUserLang(100); !ok || lang != "zh-TW" {
		t.Errorf("GetUserLang(100) = (%q, %v), want (zh-TW, true)", lang, ok)
	}
	if lang, ok := reopened.GetUserLang(200); !ok || lang != "en" {
		t.Errorf("GetUserLang(200) = (%q, %v), want (en, true)", lang, ok)
	}
	if _, ok := reopened.GetUserLang(999); ok {
		t.Errorf("GetUserLang(999) should not exist")
	}
}

func TestStoreOpenModeDefaultWhenAllowedEmpty(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "open.db")

	st, err := Open(dbPath, Settings{
		MaxConcurrent:   3,
		UserCooldownSec: 5,
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	got := st.Settings()
	if got.AccessMode != AccessModeOpen {
		t.Errorf("AccessMode = %q, want %q", got.AccessMode, AccessModeOpen)
	}
	if len(got.AllowedUsers) != 0 {
		t.Errorf("AllowedUsers = %v, want empty", got.AllowedUsers)
	}
}
