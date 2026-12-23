package bot

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"

	"github.com/muheheheh/tg-media-bot/internal/config"
	"github.com/muheheheh/tg-media-bot/internal/extractor"
	"github.com/muheheheh/tg-media-bot/internal/i18n"
	"github.com/muheheheh/tg-media-bot/internal/media"
	"github.com/muheheheh/tg-media-bot/internal/store"
)

func TestTruncateUTF16PreservesEmojiAndEntities(t *testing.T) {
	// "Hi 😀 world": 'H'(1) 'i'(1) ' '(1) '😀'(2) ' '(1) 'w'(1) 'o'(1) 'r'(1) 'l'(1) 'd'(1) = 11 UTF-16 units
	text := "Hi 😀 world"
	if got := UTF16Len(text); got != 11 {
		t.Fatalf("UTF16Len = %d, want 11", got)
	}

	entities := []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 5},   // "Hi 😀"
		&tg.MessageEntityCode{Offset: 3, Length: 8},   // "😀 world" -> will be clipped
		&tg.MessageEntityItalic{Offset: 7, Length: 4}, // "orld" -> will be dropped
	}

	// Truncate to 6 UTF-16 units: budget = 5 ("Hi 😀") + "…" (1) = 6 units.
	gotText, gotEnts := TruncateUTF16(text, entities, 6)
	if gotText != "Hi 😀…" {
		t.Fatalf("TruncateUTF16 text = %q, want %q", gotText, "Hi 😀…")
	}
	if UTF16Len(gotText) > 6 {
		t.Fatalf("truncated UTF16Len = %d > 6", UTF16Len(gotText))
	}
	if len(gotEnts) != 2 {
		t.Fatalf("len(entities) = %d, want 2", len(gotEnts))
	}
	if gotEnts[0].GetOffset() != 0 || gotEnts[0].GetLength() != 5 {
		t.Errorf("entity[0] = (%d, %d), want (0, 5)", gotEnts[0].GetOffset(), gotEnts[0].GetLength())
	}
	if gotEnts[1].GetOffset() != 3 || gotEnts[1].GetLength() != 3 {
		t.Errorf("entity[1] = (%d, %d), want (3, 3)", gotEnts[1].GetOffset(), gotEnts[1].GetLength())
	}

	// Boundary right in the middle of surrogate pair: maxUnits=5 -> budget=4.
	// "Hi " is 3 units; adding '😀' would be 5 > 4, so '😀' is NOT split.
	gotText2, _ := TruncateUTF16(text, nil, 5)
	if gotText2 != "Hi …" {
		t.Fatalf("TruncateUTF16 surrogate boundary = %q, want %q", gotText2, "Hi …")
	}
}

func TestParseTelegramLink(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantOK    bool
		isPrivate bool
		username  string
		channelID int64
		topicID   int
		msgID     int
		single    bool
	}{
		{
			name:     "public channel",
			input:    "https://t.me/telegram/123",
			wantOK:   true,
			username: "telegram",
			msgID:    123,
		},
		{
			name:     "public single",
			input:    "https://t.me/telegram/123?single",
			wantOK:   true,
			username: "telegram",
			msgID:    123,
			single:   true,
		},
		{
			name:     "public topic",
			input:    "https://t.me/mygroup/42/999",
			wantOK:   true,
			username: "mygroup",
			topicID:  42,
			msgID:    999,
		},
		{
			name:      "private channel",
			input:     "https://t.me/c/1234567890/55",
			wantOK:    true,
			isPrivate: true,
			channelID: 1234567890,
			msgID:     55,
		},
		{
			name:      "private channel single",
			input:     "https://t.me/c/1234567890/55?single",
			wantOK:    true,
			isPrivate: true,
			channelID: 1234567890,
			msgID:     55,
			single:    true,
		},
		{
			name:      "private topic",
			input:     "https://t.me/c/1234567890/7/88",
			wantOK:    true,
			isPrivate: true,
			channelID: 1234567890,
			topicID:   7,
			msgID:     88,
		},
		{
			name:   "invite link ignored",
			input:  "https://t.me/+AbCdEfGhIj",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseTelegramLink(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("ParseTelegramLink ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.IsPrivate != tc.isPrivate || got.Username != tc.username ||
				got.ChannelID != tc.channelID || got.TopicID != tc.topicID ||
				got.MessageID != tc.msgID || got.Single != tc.single {
				t.Errorf("got %+v, want private=%v user=%q chan=%d topic=%d msg=%d single=%v",
					got, tc.isPrivate, tc.username, tc.channelID, tc.topicID, tc.msgID, tc.single)
			}
		})
	}
}

func TestWebPageMediaNotInterceptedAsTransferableMedia(t *testing.T) {
	if hasTransferableMedia(&tg.MessageMediaWebPage{}) {
		t.Fatal("MessageMediaWebPage must NOT be treated as transferable media")
	}
	if !hasTransferableMedia(&tg.MessageMediaPhoto{}) {
		t.Fatal("MessageMediaPhoto should be transferable media")
	}
	if !hasTransferableMedia(&tg.MessageMediaDocument{}) {
		t.Fatal("MessageMediaDocument should be transferable media")
	}
}

type mockAlbumSender struct {
	failAlbum  bool
	albumCalls int
	singleSent int
	captions   []string
}

func (m *mockAlbumSender) SendAlbum(ctx context.Context, items []AlbumItem, caption string, entities []tg.MessageEntityClass) error {
	m.albumCalls++
	if m.failAlbum {
		return errors.New("MEDIA_INVALID")
	}
	if caption != "" {
		m.captions = append(m.captions, caption)
	}
	return nil
}

func (m *mockAlbumSender) SendSingle(ctx context.Context, item AlbumItem, caption string, entities []tg.MessageEntityClass) error {
	m.singleSent++
	if caption != "" {
		m.captions = append(m.captions, caption)
	}
	return nil
}

func TestAlbumSplittingAndFallback(t *testing.T) {
	items := make([]AlbumItem, 0, 14)
	for i := 0; i < 12; i++ {
		items = append(items, AlbumItem{Kind: AlbumKindPhotoVideo})
	}
	for i := 0; i < 2; i++ {
		items = append(items, AlbumItem{Kind: AlbumKindDocument})
	}

	batches := SplitAlbumBatches(items)
	if len(batches) != 3 {
		t.Fatalf("len(batches) = %d, want 3 (10 visual + 2 visual + 2 docs)", len(batches))
	}
	if len(batches[0].Items) != 10 || batches[0].Kind != AlbumKindPhotoVideo {
		t.Errorf("batch[0] unexpected: len=%d kind=%v", len(batches[0].Items), batches[0].Kind)
	}
	if len(batches[1].Items) != 2 || batches[1].Kind != AlbumKindPhotoVideo {
		t.Errorf("batch[1] unexpected: len=%d kind=%v", len(batches[1].Items), batches[1].Kind)
	}
	if len(batches[2].Items) != 2 || batches[2].Kind != AlbumKindDocument {
		t.Errorf("batch[2] unexpected: len=%d kind=%v", len(batches[2].Items), batches[2].Kind)
	}

	// Normal album send: 3 album calls, 0 single calls, caption attached once.
	sender := &mockAlbumSender{}
	if err := SendAlbumWithFallback(context.Background(), sender, items, "hello", nil); err != nil {
		t.Fatalf("SendAlbumWithFallback failed: %v", err)
	}
	if sender.albumCalls != 3 || sender.singleSent != 0 || len(sender.captions) != 1 {
		t.Errorf("unexpected normal send stats: %+v", sender)
	}

	// Fallback when SendAlbum fails: degrades to 14 individual SendSingle calls.
	fallbackSender := &mockAlbumSender{failAlbum: true}
	if err := SendAlbumWithFallback(context.Background(), fallbackSender, items, "hello", nil); err != nil {
		t.Fatalf("SendAlbumWithFallback fallback failed: %v", err)
	}
	if fallbackSender.singleSent != 14 || len(fallbackSender.captions) != 1 {
		t.Errorf("unexpected fallback send stats: %+v", fallbackSender)
	}
}

func TestAlbumCollectorDebounceAndOrder(t *testing.T) {
	var (
		mu       sync.Mutex
		received []*tg.Message
		done     = make(chan struct{})
	)
	collector := NewAlbumCollector(40*time.Millisecond, func(_ *ext.Context, userID int64, _ string, msgs []*tg.Message) {
		mu.Lock()
		received = msgs
		mu.Unlock()
		close(done)
	})
	defer collector.Stop()

	// Add out of order; collector should sort by message ID ascending.
	collector.Add(nil, 100, "en", &tg.Message{ID: 30, GroupedID: 999})
	collector.Add(nil, 100, "en", &tg.Message{ID: 10, GroupedID: 999})
	collector.Add(nil, 100, "en", &tg.Message{ID: 20, GroupedID: 999})

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for album flush")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 3 || received[0].ID != 10 || received[1].ID != 20 || received[2].ID != 30 {
		t.Fatalf("unexpected album order: %+v", received)
	}
}

func TestLimiterConcurrencyAndCooldown(t *testing.T) {
	lim := NewLimiter(2, 5*time.Second)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	lim.now = func() time.Time { return now }

	rel1, err := lim.Acquire(1)
	if err != nil {
		t.Fatalf("Acquire(1) failed: %v", err)
	}
	// Same user busy.
	if _, err := lim.Acquire(1); !errors.Is(err, ErrUserBusy) {
		t.Fatalf("expected ErrUserBusy, got %v", err)
	}

	rel2, err := lim.Acquire(2)
	if err != nil {
		t.Fatalf("Acquire(2) failed: %v", err)
	}
	// Global limit (2) reached.
	if _, err := lim.Acquire(3); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("expected ErrServerBusy, got %v", err)
	}

	rel1()
	// Cooldown active for user 1.
	var cdErr *CooldownError
	if _, err := lim.Acquire(1); !errors.As(err, &cdErr) {
		t.Fatalf("expected CooldownError, got %v", err)
	}

	// Advance past cooldown.
	now = now.Add(6 * time.Second)
	rel1Again, err := lim.Acquire(1)
	if err != nil {
		t.Fatalf("Acquire(1) after cooldown failed: %v", err)
	}
	rel1Again()
	rel2()
}

func TestProgressTrackerThrottling(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	var edits []string

	tracker := NewProgressTracker(2*time.Second, func(ctx context.Context, text string) error {
		edits = append(edits, text)
		return nil
	})
	tracker.now = func() time.Time { return now }

	if !tracker.Update(context.Background(), "Parsing...") {
		t.Fatal("first update should succeed")
	}
	// Within 2s -> throttled.
	now = now.Add(1 * time.Second)
	if tracker.Update(context.Background(), "Downloading 1/3") {
		t.Fatal("update within 2s should be throttled")
	}
	// After 2s -> allowed.
	now = now.Add(1500 * time.Millisecond)
	if !tracker.Update(context.Background(), "Downloading 2/3") {
		t.Fatal("update after 2s should succeed")
	}
	// Duplicate text -> skipped.
	now = now.Add(5 * time.Second)
	if tracker.Update(context.Background(), "Downloading 2/3") {
		t.Fatal("duplicate text should be skipped")
	}
	if len(edits) != 2 {
		t.Fatalf("edits = %v, want 2 entries", edits)
	}
}

func TestCacheLRUAndTTL(t *testing.T) {
	c := NewCache(2, time.Hour)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	k1 := CacheKey("douyin", "1001")
	k2 := CacheKey("instagram", "abc")
	k3 := CacheKey("douyin", "1002")

	c.Set(k1, &CachedPost{
		Platform: "douyin",
		PostID:   "1001",
		Caption:  "first",
		Audio: &extractor.AudioInfo{
			Title:   "bgm",
			URLs:    []string{"https://example.com/a.mp3"},
			Headers: map[string]string{"Referer": "https://www.douyin.com/"},
		},
	})
	c.Set(k2, &CachedPost{Platform: "instagram", PostID: "abc", Caption: "second"})
	// Touch k1 so k2 becomes LRU.
	got, ok := c.Get(k1)
	if !ok || got.Caption != "first" || got.Audio == nil || got.Audio.Headers["Referer"] != "https://www.douyin.com/" {
		t.Fatalf("Get(%s) failed: %+v %v", k1, got, ok)
	}
	c.Set(k3, &CachedPost{Platform: "douyin", PostID: "1002", Caption: "third"})
	if _, ok := c.Get(k2); ok {
		t.Error("expected k2 to be evicted")
	}
	if c.Len() != 2 {
		t.Errorf("Len = %d, want 2", c.Len())
	}

	// Advance time past TTL.
	now = now.Add(2 * time.Hour)
	if _, ok := c.Get(k1); ok {
		t.Error("expected k1 to expire after TTL")
	}
}

func TestAudioCallbackDataRoundTrip(t *testing.T) {
	data := buildAudioCallbackData("douyin", "7721738805773942180")
	if data != "audio:douyin:7721738805773942180" {
		t.Fatalf("unexpected callback data: %q", data)
	}
	platform, postID, ok := parseAudioCallbackData(data)
	if !ok || platform != "douyin" || postID != "7721738805773942180" {
		t.Fatalf("parseAudioCallbackData = (%q, %q, %v)", platform, postID, ok)
	}
	if _, _, ok := parseAudioCallbackData("audio:onlyone"); ok {
		t.Error("expected malformed callback data without postID to fail")
	}
	if _, _, ok := parseAudioCallbackData("other:douyin:123"); ok {
		t.Error("expected non-audio prefix to fail")
	}
}

func TestLimiterHotUpdateAndActiveCount(t *testing.T) {
	lim := NewLimiter(1, 10*time.Second)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	lim.now = func() time.Time { return now }

	if lim.ActiveCount() != 0 {
		t.Fatalf("ActiveCount = %d, want 0", lim.ActiveCount())
	}

	rel1, err := lim.Acquire(1)
	if err != nil {
		t.Fatalf("Acquire(1) failed: %v", err)
	}
	if lim.ActiveCount() != 1 {
		t.Fatalf("ActiveCount = %d, want 1", lim.ActiveCount())
	}
	if _, err := lim.Acquire(2); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("expected ErrServerBusy at limit 1, got %v", err)
	}

	// Hot-update concurrency to 2 and cooldown to 0s while task 1 is still active.
	lim.Update(2, 0)

	rel2, err := lim.Acquire(2)
	if err != nil {
		t.Fatalf("Acquire(2) after hot-update failed: %v", err)
	}
	if lim.ActiveCount() != 2 {
		t.Fatalf("ActiveCount = %d, want 2", lim.ActiveCount())
	}

	// Release user 1; with cooldown updated to 0s, user 1 can immediately acquire again.
	rel1()
	if lim.ActiveCount() != 1 {
		t.Fatalf("ActiveCount = %d, want 1", lim.ActiveCount())
	}
	rel1Again, err := lim.Acquire(1)
	if err != nil {
		t.Fatalf("Acquire(1) with 0s cooldown failed: %v", err)
	}

	// Lower limit below current active count: running tasks stay unaffected, new ones are blocked.
	lim.Update(1, 5*time.Second)
	if _, err := lim.Acquire(3); !errors.Is(err, ErrServerBusy) {
		t.Fatalf("expected ErrServerBusy when active(2) >= limit(1), got %v", err)
	}
	rel1Again()
	rel2()
	if lim.ActiveCount() != 0 {
		t.Fatalf("ActiveCount = %d, want 0", lim.ActiveCount())
	}
}

func TestAdminPermissionsPanelAndStateTransitions(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	cfg := config.Default()
	cfg.Telegram.AppID = 1001
	cfg.Telegram.AppHash = "hash"
	cfg.Telegram.BotToken = "token"
	cfg.Access.AdminUsers = []int64{9001}
	cfg.Runtime.MaxConcurrent = 2
	cfg.Runtime.UserCooldownSec = 5

	st, err := store.Open(dbPath, store.Settings{
		MaxConcurrent:   cfg.Runtime.MaxConcurrent,
		UserCooldownSec: cfg.Runtime.UserCooldownSec,
	})
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	defer st.Close()

	b, err := New(cfg, st, nil, nil, nil)
	if err != nil {
		t.Fatalf("bot.New failed: %v", err)
	}

	// Initially open mode: both admin and regular users are allowed.
	if !b.isOpenMode() || !b.isUserAllowed(9001) || !b.isUserAllowed(1001) {
		t.Fatalf("expected open mode initially")
	}

	// Toggle to whitelist via admin action.
	toastKey, err := b.applyAdminAction(adminActionToggleMode)
	if err != nil || toastKey != i18n.KeyAdminUpdated {
		t.Fatalf("applyAdminAction(toggle_mode) = (%q, %v)", toastKey, err)
	}
	if b.isOpenMode() {
		t.Fatalf("expected whitelist mode after toggle")
	}
	// Admin is always allowed even when not in whitelist; non-admin is blocked.
	if !b.isUserAllowed(9001) {
		t.Errorf("admin must always bypass whitelist")
	}
	if b.isUserAllowed(1001) {
		t.Errorf("non-whitelisted user should be denied in whitelist mode")
	}

	// Allow user via /admin allow <id>.
	allowMsg := b.handleAdminSubcommand(i18n.LangEN, []string{"allow", "1001"})
	if !strings.Contains(allowMsg, "1001") || !b.isUserAllowed(1001) {
		t.Errorf("allow subcommand failed: msg=%q allowed=%v", allowMsg, b.isUserAllowed(1001))
	}

	// Deny user via /admin deny <id>.
	denyMsg := b.handleAdminSubcommand(i18n.LangEN, []string{"deny", "1001"})
	if !strings.Contains(denyMsg, "1001") || b.isUserAllowed(1001) {
		t.Errorf("deny subcommand failed: msg=%q allowed=%v", denyMsg, b.isUserAllowed(1001))
	}

	// Adjust concurrency and cooldown and verify limiter hot-update.
	if _, err := b.applyAdminAction(adminActionConcInc); err != nil {
		t.Fatalf("conc:+1 failed: %v", err)
	}
	if _, err := b.applyAdminAction(adminActionCoolInc); err != nil {
		t.Fatalf("cool:+5 failed: %v", err)
	}
	cur := st.Settings()
	if cur.MaxConcurrent != 3 || cur.UserCooldownSec != 10 {
		t.Errorf("settings after adjustments = (%d, %d), want (3, 10)", cur.MaxConcurrent, cur.UserCooldownSec)
	}

	// Render panel in EN and zh-TW and verify keyboard structure.
	enText, enMarkup := b.renderAdminPanel(i18n.LangEN)
	if !strings.Contains(enText, "Whitelist") || !strings.Contains(enText, "/admin allow <user_id>") {
		t.Errorf("unexpected EN admin panel text: %q", enText)
	}
	if len(enMarkup.Rows) != 4 {
		t.Fatalf("admin panel rows = %d, want 4", len(enMarkup.Rows))
	}

	twText, twMarkup := b.renderAdminPanel(i18n.LangZhTW)
	if !strings.Contains(twText, "白名單模式") || !strings.Contains(twText, "/admin allow <user_id>") {
		t.Errorf("unexpected zh-TW admin panel text: %q", twText)
	}
	if len(twMarkup.Rows) != 4 {
		t.Fatalf("zh-TW admin panel rows = %d, want 4", len(twMarkup.Rows))
	}
}

func TestBuildPostCaptionAndFriendlyErrors(t *testing.T) {
	caption := BuildPostCaption(i18n.LangEN, "TestAuthor", "Post body", "https://www.douyin.com/video/123", 2, 3, 1)
	if !strings.Contains(caption, "Author: TestAuthor") ||
		!strings.Contains(caption, "Source: https://www.douyin.com/video/123") ||
		!strings.Contains(caption, "Sent 2/3 (1 failed)") {
		t.Fatalf("unexpected EN caption: %q", caption)
	}

	captionTW := BuildPostCaption(i18n.LangZhTW, "TestAuthor", "Post body", "https://www.douyin.com/video/123", 2, 3, 1)
	if !strings.Contains(captionTW, "作者：TestAuthor") ||
		!strings.Contains(captionTW, "原始連結：https://www.douyin.com/video/123") ||
		!strings.Contains(captionTW, "已傳送 2/3（失敗 1）") {
		t.Fatalf("unexpected zh-TW caption: %q", captionTW)
	}

	if got := FormatFriendlyError(i18n.LangEN, media.ErrFileTooLarge); !strings.Contains(got, "500 MB") {
		t.Errorf("unexpected file too large error: %q", got)
	}
	if got := FormatFriendlyError(i18n.LangEN, ErrPrivateAccessDenied); !strings.Contains(got, "current members") {
		t.Errorf("unexpected private access error: %q", got)
	}
	if got := FormatFriendlyError(i18n.LangEN, extractor.ErrNotFound); !strings.Contains(got, "not found") {
		t.Errorf("unexpected not found error: %q", got)
	}

	// UnsupportedLinkError renders localized messages in both EN and zh-TW.
	for _, tc := range []struct {
		kind   string
		wantEN string
		wantTW string
	}{
		{kind: "live", wantEN: "Live streams are not supported", wantTW: "不支援直播連結"},
		{kind: "user", wantEN: "User profiles are not supported", wantTW: "不支援帳號主頁連結"},
		{kind: "profile", wantEN: "User profiles are not supported", wantTW: "不支援帳號主頁連結"},
		{kind: "collection", wantEN: "Collections are not supported", wantTW: "不支援合集連結"},
		{kind: "story", wantEN: "Stories are not supported", wantTW: "不支援限時動態連結"},
		{kind: "unknown", wantEN: "not supported", wantTW: "不支援此連結類型"},
	} {
		err := &extractor.UnsupportedLinkError{Platform: "douyin", Kind: tc.kind}
		if got := FormatFriendlyError(i18n.LangEN, err); !strings.Contains(got, tc.wantEN) {
			t.Errorf("EN UnsupportedLinkError(%s) = %q, want substring %q", tc.kind, got, tc.wantEN)
		}
		if got := FormatFriendlyError(i18n.LangZhTW, err); !strings.Contains(got, tc.wantTW) {
			t.Errorf("zh-TW UnsupportedLinkError(%s) = %q, want substring %q", tc.kind, got, tc.wantTW)
		}
	}

	if got := FormatFriendlyError(i18n.LangEN, errors.New("some raw internal stack error")); strings.Contains(got, "raw internal") {
		t.Errorf("friendly error leaked raw error: %q", got)
	}
}
