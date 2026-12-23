# tg-media-bot

A lightweight, pure-Go Telegram media bot with zero external runtime dependencies (MIT-licensed, `CGO_ENABLED=0` static single binary), focused on two core capabilities:

1. **Telegram Message Relay**: Convert public, topic, or private channel message links—or directly forwarded photos, videos, documents, and albums—into forwardable messages.
2. **Cookie-Free Multi-Platform Media Extraction**: Extract original photos, videos, carousels, GIFs, Live Photos, and background audio directly from **Douyin**, **X (Twitter)**, and **Instagram** links without logging in or configuring cookies.

## Features

- **Telegram Message Link & Media Relay**
  - Supports `https://t.me/<username>/<msg_id>`, `https://t.me/<username>/<topic>/<msg_id>`, `https://t.me/c/<channel_id>/<msg_id>`, and `?single` for single-item album selection.
  - Debounces and groups incoming media albums (`GroupedID`) automatically to preserve original order.
  - In open-access mode (when `allowed_users` is empty), verifies that the requester is a current member of the target private channel via `channels.getParticipant` before relaying `t.me/c/...` links.
  - Truncates captions by Telegram UTF-16 code units (≤ 1024) while preserving emoji and entity boundaries.
- **Cookie-Free Multi-Platform Extraction (Douyin, X / Twitter, Instagram)**
  - **Douyin**: Pure HTTP dual-channel parser (`api.amemv.com` primary + `iesdouyin.com` `_ROUTER_DATA` fallback)—watermark-free videos, image albums, Live Photos, and background audio.
  - **X (Twitter)**: Pure HTTP JSON dual-channel parser (`api.vxtwitter.com` primary + `api.fxtwitter.com` fallback)—supports `x.com`, `twitter.com`, `mobile.*`, `fxtwitter.com`, and `vxtwitter.com` status links, including photos, videos, GIFs, and quoted-tweet media fallback.
  - **Instagram**: Zero-cookie dual-channel parser (anonymous `PolarisPostActionLoadPostQueryQuery` GraphQL with short-lived in-memory CSRF session + public `embed/captioned/` HTML fallback)—supports `/p/`, `/reel/`, `/reels/`, `/tv/`, and `instagr.am/p/` links for single photos, videos/Reels, and multi-item carousels.
  - Automatically converts WebP to JPEG (quality 92), sends oversized/long/HEIC/AVIF/≥ 10 MB images as documents, generates compliant video thumbnails (≤ 320 px, ≤ 200 KB), splits visual items and documents into separate albums (≤ 10 items each), and falls back to item-by-item delivery if an album send fails.
  - Built-in in-memory LRU + TTL media cache (`<platform>:<postID>`, 200 entries / 6 hours) and inline audio extraction and source link buttons.
- **Lightweight, Resilient & Self-Contained**
  - Single static `CGO_ENABLED=0` binary—no `ffmpeg`, `yt-dlp`, Chromium, Python, Node.js, or external database required.
  - Pure-Go SQLite runtime state (`data/state.db`, WAL mode) persisting access mode, whitelist, concurrency limit, cooldown, and per-user language preferences across restarts.
  - Global concurrency pool (default 3), per-user single-task + 5s cooldown rate limiting (hot-reloadable via `/admin`), 500 MB per-file download cap, and 5-minute task timeout.
  - Per-user localization (`en` / `zh-TW`) via `/lang`, with automatic fallback to the user's Telegram language setting.
  - Admin inline control panel (`/admin`) for `ADMIN_USERS` to toggle Open/Whitelist mode, adjust concurrency (`1..20`) and cooldown (`0..60s`), and manage whitelist users (`/admin allow <user_id>` / `/admin deny <user_id>`).

## Quick Start

### 1. Configuration

Copy the example config and fill in your Telegram `app_id`, `app_hash`, and `bot_token`:

```bash
cp config.example.toml config.toml
```

All settings can also be overridden via environment variables:

| Variable | Description | Default |
| --- | --- | --- |
| `APP_ID` | Telegram API ID | Required |
| `APP_HASH` | Telegram API Hash | Required |
| `BOT_TOKEN` | Telegram Bot Token | Required |
| `SESSION_PATH` | Session storage file path | `data/session.db` |
| `STATE_PATH` | SQLite runtime state database path | `data/state.db` |
| `ALLOWED_USERS` | Comma-separated initial whitelist user IDs (empty = open to all) | Empty (open) |
| `ADMIN_USERS` | Comma-separated Telegram admin user IDs for `/admin` | Empty |
| `PROXY` / `PROXY_URL` | Optional proxy (`socks5://...` or `http://...`) | Empty |
| `LOG_LEVEL` | Log level (`debug` / `info` / `warn` / `error`) | `info` |
| `TEMP_DIR` | Temporary download directory (cleaned on start/exit) | `data/tmp` |
| `MAX_CONCURRENT` | Global max concurrent extraction tasks | `3` |
| `USER_COOLDOWN_SEC` | Per-user cooldown between tasks (seconds) | `5` |
| `TASK_TIMEOUT_SEC` | Per-task timeout (seconds) | `300` |
| `MAX_FILE_SIZE_MB` | Max downloadable file size (MB) | `500` |

### 2. Build & Run

```bash
make build
./bin/tg-media-bot -config config.toml
```

Or run with Docker Compose:

```bash
docker compose up -d --build
```

For Linux systemd deployment, see [deploy/tg-media-bot.service](deploy/tg-media-bot.service).

## Commands

- `/start` — Introduction and quick examples
- `/help` — Supported formats, limits, and usage notes
- `/lang` — Switch display language (`en` / `zh-TW`)
- `/admin` — Admin-only status & control panel (`ADMIN_USERS`; not listed in the public command menu), plus `/admin allow <user_id>` and `/admin deny <user_id>`

## Project Layout

```text
cmd/tg-media-bot/main.go            # Entry point & wiring (config, store, extractor.Registry, bot)
internal/
├── config/                         # TOML + env configuration (platform- and Telegram-agnostic)
├── store/                          # Pure-Go SQLite persistence for runtime settings & user languages
├── i18n/                           # Zero-dependency per-user localization (en, zh-TW)
├── media/                          # Generic media downloader & image/thumbnail processing
├── extractor/                      # Multi-platform extraction interface, Registry & unified models
│   ├── douyin/                     # Cookie-free Douyin extractor (amemv + iesdouyin fallback)
│   ├── twitter/                    # Cookie-free X (Twitter) extractor (vxtwitter + fxtwitter fallback)
│   └── instagram/                  # Cookie-free Instagram extractor (anonymous GraphQL + embed fallback)
└── bot/                            # Telegram adapter (routing, TG relay, extractor handler, admin/lang panels, cache, limits, progress)
```

## Extending with New Platforms

`internal/bot` is completely decoupled from concrete platforms via `extractor.Registry`. Adding a new platform takes two steps:

1. Implement `extractor.Extractor` (`Name`, `DisplayName`, `Match`, `Resolve`, `Extract`) under `internal/extractor/<platform>/`, attaching any platform-specific download headers (`Headers`) on the returned `extractor.Post`, `MediaItem`, or `AudioInfo`.
2. Register the new extractor in `cmd/tg-media-bot/main.go` via `extractor.NewRegistry(...)`.

Every registered extractor automatically inherits concurrency control, per-user cooldowns, throttled progress updates, media downloading and format conversion, `<platform>:<postID>` caching, album grouping with fallback, and inline audio extraction buttons.

## License

[MIT](LICENSE)
