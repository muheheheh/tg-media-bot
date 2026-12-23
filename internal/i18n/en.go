package i18n

var messagesEN = map[Key]string{
	KeyStart: `Hi! I am a media relay and extraction bot focused on two features:

1. Telegram Message Relay
Send a Telegram message link or forward photos, videos, files, or albums to receive them as forwardable messages.

2. Cookie-Free Media Extraction (Douyin / X / Instagram)
Paste a Douyin, X (Twitter), or Instagram post link to extract original photos, videos, carousels, Live Photos, and background audio without logging in.

Examples:
• https://t.me/telegram/1
• https://www.douyin.com/video/7372484719365098803
• https://x.com/user/status/1234567890123456789
• https://www.instagram.com/p/CxYz1234567/

Send /help for supported formats and limits, or /lang to switch language.`,

	KeyHelp: `Supported Formats & Usage

1. Telegram Message Relay
• Public channel/group: https://t.me/<username>/<msg_id>
• Public topic group: https://t.me/<username>/<topic_id>/<msg_id>
• Private channel/group: https://t.me/c/<channel_id>/<msg_id>
• Single item from an album: append ?single to the link
• Forward or send photos, videos, documents, or albums directly in private chat (albums are grouped in original order)
Note: In open-access mode, private channel links require you to be a current member of that channel.

2. Cookie-Free Media Extraction
• Douyin: share texts, v.douyin.com short links, douyin.com/video|note|slides, iesdouyin.com/share, and modal_id links (watermark-free videos, image albums, Live Photos, and "🎵 Extract Audio")
• X (Twitter): x.com / twitter.com / fxtwitter.com / vxtwitter.com status links (photos, videos, GIFs, and quoted media)
• Instagram: instagram.com/p|reel|reels|tv and instagr.am/p links (photos, Reels, videos, and carousels)
• User profiles, collections, live streams, and Stories are not supported

3. Limits & Commands
• Private chats only
• 1 active task per user with configurable cooldown
• Max 500 MB per file, 5-minute timeout per task
• /lang to switch display language`,

	KeyFallbackGuide: `No Telegram, Douyin, X, Instagram link, or media detected.

You can send:
• A Telegram message link (e.g. https://t.me/telegram/1)
• A Douyin, X (Twitter), or Instagram post link
• Photos, videos, files, or albums

Send /help for full usage details.`,

	KeyPermissionDenied: "You do not have permission to use this bot.",

	KeyProgressParsing:     "⏳ Parsing %s link...",
	KeyProgressDownloading: "⬇️ Downloading media (%d/%d)...",
	KeyProgressUploading:   "⬆️ Uploading media (%d/%d)...",

	KeyCaptionAuthor:  "Author: %s",
	KeyCaptionSource:  "Source: %s",
	KeyCaptionPartial: "⚠️ Sent %d/%d (%d failed)",
	KeyActionsLabel:   "Actions:",

	KeyBtnExtractAudio: "🎵 Extract Audio",
	KeyBtnSource:       "🔗 Source",
	KeyAudioExtracting: "Extracting audio...",

	KeyErrUnsupportedLive:       "Live streams are not supported. Please send a specific video or image post link.",
	KeyErrUnsupportedUser:       "User profiles are not supported. Please send a specific video or image post link.",
	KeyErrUnsupportedCollection: "Collections are not supported. Please send a single video or image post link.",
	KeyErrUnsupportedStory:      "Stories are not supported. Please send a public post or Reel link instead.",
	KeyErrUnsupportedLink:       "This link type is not supported.",
	KeyErrCooldown:              "Too many requests. Please wait %d seconds and try again.",
	KeyErrUserBusy:              "You already have an active task. Please wait for it to finish.",
	KeyErrServerBusy:            "The processing queue is currently full. Please try again later.",
	KeyErrPrivateAccessDenied:   "Only current members of this private channel or group can relay this link.",
	KeyErrMessageNotFound:       "Telegram message not found. Please check the link or bot permissions.",
	KeyErrPostNotFound:          "Post not found. It may have been deleted, set to private, or the link is invalid.",
	KeyErrEmptyMedia:            "No downloadable photos or videos found in this post.",
	KeyErrParseFailed:           "Failed to parse the link. Please try again later.",
	KeyErrFileTooLarge:          "File exceeds the 500 MB single-file limit.",
	KeyErrTimeout:               "Request timed out. Please try again later.",
	KeyErrCanceled:              "Task was canceled.",
	KeyErrFloodWait:             "Telegram rate limit hit. Please try again later.",
	KeyErrChannelAccess:         "The bot cannot access this channel or group. Please verify it is public or properly authorized.",
	KeyErrMessageDeleted:        "Message does not exist or has been deleted.",
	KeyErrPhotoDimensions:       "Image dimensions exceed Telegram limits.",
	KeyErrGeneric:               "Processing failed. Please try again later.",

	KeyLangPrompt:  "Current language: %s\nSelect your preferred language:",
	KeyLangUpdated: "Language updated to %s.",
	KeyLangNameEN:  "English",
	KeyLangNameTW:  "zh-TW",

	KeyAdminStatus: `Admin Panel

• Access Mode: %s
• Whitelisted Users: %d
• Max Concurrency: %d
• User Cooldown: %ds
• Max File Size: %d MB
• Active Tasks: %d
• Cached Posts: %d

Manage whitelist: /admin allow <user_id> | /admin deny <user_id>`,

	KeyAdminModeOpen:           "Open",
	KeyAdminModeWhitelist:      "Whitelist",
	KeyAdminBtnSwitchWhitelist: "🔒 Switch to Whitelist",
	KeyAdminBtnSwitchOpen:      "🌐 Switch to Open",
	KeyAdminBtnConcDec:         "Concurrency -1",
	KeyAdminBtnConcInc:         "Concurrency +1",
	KeyAdminBtnCoolDec:         "Cooldown -5s",
	KeyAdminBtnCoolInc:         "Cooldown +5s",
	KeyAdminBtnRefresh:         "🔄 Refresh",
	KeyAdminRefreshed:          "Refreshed",
	KeyAdminUpdated:            "Updated",
	KeyAdminAllowAdded:         "Added user %d to the whitelist.",
	KeyAdminAllowExists:        "User %d is already in the whitelist.",
	KeyAdminDenyRemoved:        "Removed user %d from the whitelist.",
	KeyAdminDenyNotFound:       "User %d is not in the whitelist.",
	KeyAdminInvalidUsage:       "Usage: /admin allow <user_id> or /admin deny <user_id>",
	KeyAdminNoPermission:       "Administrator permission is required.",
}
