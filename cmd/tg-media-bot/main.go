package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/muheheheh/tg-media-bot/internal/bot"
	"github.com/muheheheh/tg-media-bot/internal/config"
	"github.com/muheheheh/tg-media-bot/internal/extractor"
	"github.com/muheheheh/tg-media-bot/internal/extractor/douyin"
	"github.com/muheheheh/tg-media-bot/internal/extractor/instagram"
	"github.com/muheheheh/tg-media-bot/internal/extractor/twitter"
	"github.com/muheheheh/tg-media-bot/internal/store"
)

func main() {
	cfgPath := flag.String("config", "config.toml", "path to TOML configuration file")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		slog.Error("failed to load configuration", "err", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.Runtime.LogLevel)
	slog.SetDefault(logger)

	stateStore, err := store.Open(cfg.Runtime.StatePath, store.Settings{
		AllowedUsers:    cfg.Access.AllowedUsers,
		MaxConcurrent:   cfg.Runtime.MaxConcurrent,
		UserCooldownSec: cfg.Runtime.UserCooldownSec,
	})
	if err != nil {
		logger.Error("failed to open state store", "path", cfg.Runtime.StatePath, "err", err)
		os.Exit(1)
	}
	defer stateStore.Close()

	httpClient, err := bot.NewHTTPClient(cfg.Proxy.URL)
	if err != nil {
		logger.Error("failed to initialize http client", "err", err)
		os.Exit(1)
	}

	registry := extractor.NewRegistry(
		douyin.NewParser(httpClient),
		twitter.New(httpClient),
		instagram.New(httpClient),
	)

	instance, err := bot.New(cfg, stateStore, registry, httpClient, logger)
	if err != nil {
		logger.Error("failed to initialize bot", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := instance.Run(ctx); err != nil {
		logger.Error("bot exited with error", "err", err)
		os.Exit(1)
	}
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: lvl,
	}))
}
