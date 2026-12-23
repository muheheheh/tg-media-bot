package bot

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/celestix/gotgproto"
	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/dispatcher/handlers/filters"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/sessionMaker"
	"github.com/glebarez/sqlite"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/tg"
	"golang.org/x/net/proxy"

	"github.com/muheheheh/tg-media-bot/internal/config"
	"github.com/muheheheh/tg-media-bot/internal/extractor"
)

// Bot coordinates Telegram updates, Telegram link/media resending, and multi-platform extraction.
type Bot struct {
	cfg            *config.Config
	logger         *slog.Logger
	baseCtx        context.Context
	client         *gotgproto.Client
	httpClient     *http.Client
	registry       *extractor.Registry
	cache          *Cache
	limiter        *Limiter
	albumCollector *AlbumCollector
}

// New constructs a Bot instance without connecting yet.
// If httpClient is nil, a default client configured with cfg.Proxy.URL is created.
func New(cfg *config.Config, registry *extractor.Registry, httpClient *http.Client, logger *slog.Logger) (*Bot, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if registry == nil {
		registry = extractor.NewRegistry()
	}
	if httpClient == nil {
		var err error
		httpClient, err = NewHTTPClient(cfg.Proxy.URL)
		if err != nil {
			return nil, fmt.Errorf("build http client: %w", err)
		}
	}

	b := &Bot{
		cfg:        cfg,
		logger:     logger,
		baseCtx:    context.Background(),
		httpClient: httpClient,
		registry:   registry,
		cache:      NewCache(DefaultCacheCapacity, DefaultCacheTTL),
		limiter:    NewLimiter(cfg.Runtime.MaxConcurrent, cfg.UserCooldown()),
	}
	b.albumCollector = NewAlbumCollector(DefaultAlbumWindow, b.onDirectAlbumFlush)
	return b, nil
}

// Run starts the Telegram MTProto client and blocks until ctx is canceled.
func (b *Bot) Run(ctx context.Context) error {
	b.baseCtx = ctx

	if err := b.resetTempDir(); err != nil {
		return fmt.Errorf("prepare temp_dir: %w", err)
	}
	defer b.cleanupTempDir()
	defer b.albumCollector.Stop()

	sessionDir := filepath.Dir(b.cfg.Telegram.SessionPath)
	if sessionDir != "" && sessionDir != "." {
		if err := os.MkdirAll(sessionDir, 0o755); err != nil {
			return fmt.Errorf("create session directory: %w", err)
		}
	}

	opts := &gotgproto.ClientOpts{
		Context:          ctx,
		DisableCopyright: true,
		Session:          sessionMaker.SqlSession(sqlite.Open(b.cfg.Telegram.SessionPath)),
		ErrorHandler: func(ectx *ext.Context, update *ext.Update, err string) error {
			b.logger.Error("dispatcher handler error", "err", err)
			return nil
		},
		PanicHandler: func(ectx *ext.Context, update *ext.Update, r string) {
			b.logger.Error("dispatcher handler panic", "panic", r)
		},
	}

	if resolver, err := buildDCResolver(b.cfg.Proxy.URL); err != nil {
		return fmt.Errorf("configure telegram proxy: %w", err)
	} else if resolver != nil {
		opts.Resolver = resolver
	}

	client, err := gotgproto.NewClient(
		b.cfg.Telegram.AppID,
		b.cfg.Telegram.AppHash,
		gotgproto.ClientTypeBot(b.cfg.Telegram.BotToken),
		opts,
	)
	if err != nil {
		return fmt.Errorf("start telegram client: %w", err)
	}
	b.client = client

	b.registerHandlers(client.Dispatcher)

	b.logger.Info("tg-media-bot started",
		"bot_username", client.Self.Username,
		"open_mode", b.cfg.IsOpenMode(),
		"max_concurrent", b.cfg.Runtime.MaxConcurrent,
		"extractors", len(b.registry.List()),
	)

	<-ctx.Done()
	b.logger.Info("shutting down tg-media-bot")
	client.Stop()
	return nil
}

func (b *Bot) registerHandlers(dp dispatcher.Dispatcher) {
	dp.AddHandlerToGroup(handlers.NewCommand("start", b.handleStart), 0)
	dp.AddHandlerToGroup(handlers.NewCommand("help", b.handleHelp), 0)
	dp.AddHandlerToGroup(handlers.NewCallbackQuery(filters.CallbackQuery.Prefix(audioCallbackPrefix), b.handleAudioCallback), 0)
	dp.AddHandlerToGroup(handlers.NewMessage(filters.Message.All, b.handleIncomingMessage), 1)
}

func (b *Bot) handleIncomingMessage(ectx *ext.Context, update *ext.Update) error {
	if !isPrivateUserMessage(update) {
		return dispatcher.EndGroups
	}

	user := update.EffectiveUser()
	msg := update.EffectiveMessage
	if user == nil || msg == nil || msg.Message == nil {
		return dispatcher.EndGroups
	}

	if !b.cfg.IsUserAllowed(user.ID) {
		b.sendText(ectx, user.ID, msg.ID, "You do not have permission to use this bot.")
		return dispatcher.EndGroups
	}

	// Direct media (photo/video/document/audio/album).
	// Note: hasTransferableMedia explicitly returns false for MessageMediaWebPage
	// so URLs with link previews flow through to Telegram/platform link handlers.
	if hasTransferableMedia(msg.Media) {
		if msg.GroupedID != 0 {
			b.albumCollector.Add(ectx, user.ID, msg.Message)
			return dispatcher.EndGroups
		}
		b.handleDirectMediaSingle(ectx, user.ID, msg.Message)
		return dispatcher.EndGroups
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return dispatcher.EndGroups
	}

	// Telegram message link.
	if link, ok := ParseTelegramLink(text); ok {
		b.handleTelegramLink(ectx, update, link)
		return dispatcher.EndGroups
	}

	// Registered platform extractors (Douyin, future Instagram/XHS/X, etc.).
	if extImpl, _, ok := b.registry.Match(text); ok {
		b.handleExtractMessage(ectx, update, extImpl, text)
		return dispatcher.EndGroups
	}

	// Unrecognized private text: send friendly guidance.
	b.sendText(ectx, user.ID, msg.ID, fallbackGuideText)
	return dispatcher.EndGroups
}

func (b *Bot) handleDirectMediaSingle(ectx *ext.Context, userID int64, msg *tg.Message) {
	release, err := b.limiter.Acquire(userID)
	if err != nil {
		b.sendText(ectx, userID, msg.ID, FormatFriendlyError(err))
		return
	}
	go func() {
		defer release()
		taskCtx, cancel := context.WithTimeout(b.baseCtx, b.cfg.TaskTimeout())
		defer cancel()

		if err := b.resendTelegramMessages(taskCtx, ectx, userID, msg.ID, []*tg.Message{msg}); err != nil {
			b.logger.Warn("direct media resend failed", "user_id", userID, "msg_id", msg.ID, "err", err)
			b.sendText(ectx, userID, msg.ID, FormatFriendlyError(err))
		}
	}()
}

func (b *Bot) onDirectAlbumFlush(ectx *ext.Context, userID int64, msgs []*tg.Message) {
	if len(msgs) == 0 {
		return
	}
	replyToID := msgs[0].ID

	release, err := b.limiter.Acquire(userID)
	if err != nil {
		b.sendText(ectx, userID, replyToID, FormatFriendlyError(err))
		return
	}
	go func() {
		defer release()
		taskCtx, cancel := context.WithTimeout(b.baseCtx, b.cfg.TaskTimeout())
		defer cancel()

		if err := b.resendTelegramMessages(taskCtx, ectx, userID, replyToID, msgs); err != nil {
			b.logger.Warn("direct album resend failed", "user_id", userID, "count", len(msgs), "err", err)
			b.sendText(ectx, userID, replyToID, FormatFriendlyError(err))
		}
	}()
}

// isPrivateUserMessage ensures we only respond to private user messages
// and ignore group chats, channels, and outgoing bot messages.
func isPrivateUserMessage(update *ext.Update) bool {
	if update == nil || update.EffectiveMessage == nil || update.EffectiveMessage.Message == nil {
		return false
	}
	if update.EffectiveMessage.Out {
		return false
	}
	if update.GetChannel() != nil || update.GetChat() != nil {
		return false
	}
	return update.GetUserChat() != nil
}

func (b *Bot) resetTempDir() error {
	if b.cfg.Runtime.TempDir == "" {
		return nil
	}
	if err := os.RemoveAll(b.cfg.Runtime.TempDir); err != nil {
		return err
	}
	return os.MkdirAll(b.cfg.Runtime.TempDir, 0o755)
}

func (b *Bot) cleanupTempDir() {
	if b.cfg.Runtime.TempDir == "" {
		return
	}
	entries, err := os.ReadDir(b.cfg.Runtime.TempDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(b.cfg.Runtime.TempDir, entry.Name()))
	}
}

// NewHTTPClient creates an outbound HTTP client with optional HTTP/HTTPS/SOCKS5 proxy support.
func NewHTTPClient(proxyRaw string) (*http.Client, error) {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	if strings.TrimSpace(proxyRaw) != "" {
		u, err := url.Parse(strings.TrimSpace(proxyRaw))
		if err != nil {
			return nil, fmt.Errorf("invalid proxy url: %w", err)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			transport.Proxy = http.ProxyURL(u)
		case "socks5", "socks5h":
			dialer, err := proxy.FromURL(u, proxy.Direct)
			if err != nil {
				return nil, fmt.Errorf("create socks5 dialer: %w", err)
			}
			transport.Proxy = nil
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if cd, ok := dialer.(proxy.ContextDialer); ok {
					return cd.DialContext(ctx, network, addr)
				}
				return dialer.Dial(network, addr)
			}
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q", u.Scheme)
		}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   25 * time.Second,
	}, nil
}

func buildDCResolver(proxyRaw string) (dcs.Resolver, error) {
	if strings.TrimSpace(proxyRaw) == "" {
		return nil, nil
	}
	u, err := url.Parse(strings.TrimSpace(proxyRaw))
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "socks5", "socks5h":
		dialer, err := proxy.FromURL(u, proxy.Direct)
		if err != nil {
			return nil, err
		}
		return dcs.Plain(dcs.PlainOptions{
			Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if cd, ok := dialer.(proxy.ContextDialer); ok {
					return cd.DialContext(ctx, network, addr)
				}
				return dialer.Dial(network, addr)
			},
		}), nil
	default:
		// HTTP proxy applies to outbound HTTP client; MTProto uses direct connection unless SOCKS5 is given.
		return nil, nil
	}
}
