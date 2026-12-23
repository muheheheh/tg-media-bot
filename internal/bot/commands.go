package bot

import (
	"strings"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"
)

const startMessageText = `Hi! I am a media relay and extraction bot focused on two features:

1. Telegram Message Relay
Send a Telegram message link or forward photos, videos, files, or albums to receive them as forwardable messages.

2. Cookie-Free Douyin Extraction
Paste a Douyin share text or link to extract watermark-free videos, image albums, Live Photos, and background audio.

Examples:
• https://t.me/telegram/1
• https://www.douyin.com/video/7372484719365098803

Send /help for supported formats and limits.`

const helpMessageText = `Supported Formats & Usage

1. Telegram Message Relay
• Public channel/group: https://t.me/<username>/<msg_id>
• Public topic group: https://t.me/<username>/<topic_id>/<msg_id>
• Private channel/group: https://t.me/c/<channel_id>/<msg_id>
• Single item from an album: append ?single to the link
• Forward or send photos, videos, documents, or albums directly in private chat (albums are grouped in original order)
Note: In open-access mode, private channel links require you to be a current member of that channel.

2. Cookie-Free Douyin Extraction
• Supports share texts, v.douyin.com short links, douyin.com/video|note|slides, iesdouyin.com/share, and modal_id links
• Supports watermark-free videos, image albums, Live Photos, and the "🎵 Extract Audio" button
• User profiles, collections, and live streams are not supported

3. Limits
• Private chats only
• 1 active task per user with a 5-second cooldown
• Max 500 MB per file, 5-minute timeout per task`

const fallbackGuideText = `No Telegram link, Douyin link, or media detected.

You can send:
• A Telegram message link (e.g. https://t.me/telegram/1)
• A Douyin share text or post link (e.g. https://v.douyin.com/...)
• Photos, videos, files, or albums

Send /help for full usage details.`

func (b *Bot) handleStart(ectx *ext.Context, update *ext.Update) error {
	if !isPrivateUserMessage(update) {
		return dispatcher.EndGroups
	}
	user := update.EffectiveUser()
	if user == nil || !b.cfg.IsUserAllowed(user.ID) {
		if user != nil {
			b.sendText(ectx, user.ID, update.EffectiveMessage.ID, "You do not have permission to use this bot.")
		}
		return dispatcher.EndGroups
	}
	b.sendText(ectx, user.ID, update.EffectiveMessage.ID, startMessageText)
	return dispatcher.EndGroups
}

func (b *Bot) handleHelp(ectx *ext.Context, update *ext.Update) error {
	if !isPrivateUserMessage(update) {
		return dispatcher.EndGroups
	}
	user := update.EffectiveUser()
	if user == nil || !b.cfg.IsUserAllowed(user.ID) {
		if user != nil {
			b.sendText(ectx, user.ID, update.EffectiveMessage.ID, "You do not have permission to use this bot.")
		}
		return dispatcher.EndGroups
	}
	b.sendText(ectx, user.ID, update.EffectiveMessage.ID, helpMessageText)
	return dispatcher.EndGroups
}

func (b *Bot) sendText(ectx *ext.Context, chatID int64, replyToID int, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	req := &tg.MessagesSendMessageRequest{
		Message:   text,
		NoWebpage: true,
	}
	if replyToID > 0 {
		req.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: replyToID}
	}
	if _, err := ectx.SendMessage(chatID, req); err != nil {
		b.logger.Warn("send text failed", "chat_id", chatID, "err", err)
	}
}
