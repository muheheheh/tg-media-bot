package bot

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
)

var (
	// ErrPrivateAccessDenied is returned when a non-member requests a private channel link in open mode.
	ErrPrivateAccessDenied = errors.New("private channel access denied")
	// ErrMessageNotFound is returned when the referenced Telegram message cannot be retrieved.
	ErrMessageNotFound = errors.New("telegram message not found")
)

// TelegramLink represents a parsed t.me message URL.
type TelegramLink struct {
	IsPrivate bool
	Username  string
	ChannelID int64
	TopicID   int
	MessageID int
	Single    bool
}

var tgURLRe = regexp.MustCompile(`https?://(?:t\.me|telegram\.me|telegram\.dog)/[A-Za-z0-9_/\-?=&%]+`)

// ParseTelegramLink extracts and parses the first Telegram message link from text.
// Supported forms:
//   - https://t.me/<username>/<msg_id>[?single]
//   - https://t.me/<username>/<topic_id>/<msg_id>[?single]
//   - https://t.me/c/<channel_id>/<msg_id>[?single]
//   - https://t.me/c/<channel_id>/<topic_id>/<msg_id>[?single]
func ParseTelegramLink(text string) (*TelegramLink, bool) {
	matches := tgURLRe.FindAllString(text, -1)
	for _, raw := range matches {
		cleaned := strings.TrimRight(raw, ".,;!?)'\"")
		if link, ok := parseSingleTelegramURL(cleaned); ok {
			return link, true
		}
	}
	return nil, false
}

func parseSingleTelegramURL(raw string) (*TelegramLink, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	q := u.Query()
	single := q.Has("single")

	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 2 {
		return nil, false
	}

	// Private channel/supergroup: /c/<channel_id>/<msg_id> or /c/<channel_id>/<topic_id>/<msg_id>
	if segs[0] == "c" {
		if len(segs) != 3 && len(segs) != 4 {
			return nil, false
		}
		chanID, err := strconv.ParseInt(segs[1], 10, 64)
		if err != nil || chanID <= 0 {
			return nil, false
		}
		link := &TelegramLink{
			IsPrivate: true,
			ChannelID: chanID,
			Single:    single,
		}
		if len(segs) == 3 {
			msgID, err := strconv.Atoi(segs[2])
			if err != nil || msgID <= 0 {
				return nil, false
			}
			link.MessageID = msgID
			return link, true
		}
		topicID, err1 := strconv.Atoi(segs[2])
		msgID, err2 := strconv.Atoi(segs[3])
		if err1 != nil || err2 != nil || topicID <= 0 || msgID <= 0 {
			return nil, false
		}
		link.TopicID = topicID
		link.MessageID = msgID
		return link, true
	}

	// Public channel/group: /<username>/<msg_id> or /<username>/<topic_id>/<msg_id>
	username := segs[0]
	if username == "" || strings.HasPrefix(username, "+") || username == "joinchat" || username == "addstickers" || username == "s" {
		return nil, false
	}
	if len(segs) != 2 && len(segs) != 3 {
		return nil, false
	}
	link := &TelegramLink{
		IsPrivate: false,
		Username:  username,
		Single:    single,
	}
	if len(segs) == 2 {
		msgID, err := strconv.Atoi(segs[1])
		if err != nil || msgID <= 0 {
			return nil, false
		}
		link.MessageID = msgID
		return link, true
	}
	topicID, err1 := strconv.Atoi(segs[1])
	msgID, err2 := strconv.Atoi(segs[2])
	if err1 != nil || err2 != nil || topicID <= 0 || msgID <= 0 {
		return nil, false
	}
	link.TopicID = topicID
	link.MessageID = msgID
	return link, true
}

func (b *Bot) handleTelegramLink(ectx *ext.Context, update *ext.Update, link *TelegramLink) {
	user := update.EffectiveUser()
	if user == nil {
		return
	}
	chatID := user.ID
	replyToID := update.EffectiveMessage.ID
	lang := b.resolveUserLang(user.ID, user.LangCode)

	release, err := b.limiter.Acquire(chatID)
	if err != nil {
		b.sendText(ectx, chatID, replyToID, FormatFriendlyError(lang, err))
		return
	}

	go func() {
		defer release()

		taskCtx, cancel := context.WithTimeout(b.baseCtx, b.cfg.TaskTimeout())
		defer cancel()

		if err := b.processTelegramLink(taskCtx, ectx, user, chatID, replyToID, link); err != nil {
			b.logger.Warn("telegram link processing failed",
				"user_id", chatID,
				"private", link.IsPrivate,
				"channel_id", link.ChannelID,
				"username", link.Username,
				"msg_id", link.MessageID,
				"err", err,
			)
			b.sendText(ectx, chatID, replyToID, FormatFriendlyError(lang, err))
		}
	}()
}

func (b *Bot) processTelegramLink(taskCtx context.Context, ectx *ext.Context, user *tg.User, chatID int64, replyToID int, link *TelegramLink) error {
	var (
		sourceChatID int64
		inputChannel *tg.InputChannel
	)

	if link.IsPrivate {
		sourceChatID = link.ChannelID
		peer, err := ectx.ResolveInputPeerById(link.ChannelID)
		if err != nil {
			// Also try Bot API -100 prefixed channel ID format if peer storage indexes it that way.
			altID, _ := strconv.ParseInt("-100"+strconv.FormatInt(link.ChannelID, 10), 10, 64)
			if altID != 0 {
				peer, err = ectx.ResolveInputPeerById(altID)
				if err == nil {
					sourceChatID = altID
				}
			}
		}
		if err != nil {
			return ErrPrivateAccessDenied
		}
		chPeer, ok := peer.(*tg.InputPeerChannel)
		if !ok {
			return ErrPrivateAccessDenied
		}
		inputChannel = &tg.InputChannel{
			ChannelID:  chPeer.ChannelID,
			AccessHash: chPeer.AccessHash,
		}

		// Open-mode security check: requester MUST be a current member of the private channel.
		if b.isOpenMode() {
			if err := verifyPrivateChannelMembership(taskCtx, ectx.Raw, inputChannel, user); err != nil {
				return ErrPrivateAccessDenied
			}
		}
	} else {
		resolved, err := ectx.ResolveUsername(link.Username)
		if err != nil || resolved == nil {
			return ErrMessageNotFound
		}
		sourceChatID = resolved.GetID()
	}

	msgs, err := fetchMessagesForLink(ectx, sourceChatID, link.MessageID, link.Single)
	if err != nil || len(msgs) == 0 {
		return ErrMessageNotFound
	}

	return b.resendTelegramMessages(taskCtx, ectx, chatID, replyToID, msgs)
}

func verifyPrivateChannelMembership(ctx context.Context, raw *tg.Client, channel *tg.InputChannel, user *tg.User) error {
	if raw == nil || channel == nil || user == nil {
		return ErrPrivateAccessDenied
	}
	resp, err := raw.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{
		Channel: channel,
		Participant: &tg.InputPeerUser{
			UserID:     user.ID,
			AccessHash: user.AccessHash,
		},
	})
	if err != nil || resp == nil || resp.Participant == nil {
		return ErrPrivateAccessDenied
	}
	// Reject banned/left participants explicitly.
	switch resp.Participant.(type) {
	case *tg.ChannelParticipantLeft, *tg.ChannelParticipantBanned:
		return ErrPrivateAccessDenied
	default:
		return nil
	}
}

func fetchMessagesForLink(ectx *ext.Context, sourceChatID int64, msgID int, single bool) ([]*tg.Message, error) {
	rawMsgs, err := ectx.GetMessages(sourceChatID, []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}})
	if err != nil || len(rawMsgs) == 0 {
		return nil, ErrMessageNotFound
	}
	target, ok := rawMsgs[0].(*tg.Message)
	if !ok || target == nil {
		return nil, ErrMessageNotFound
	}

	if single || target.GroupedID == 0 {
		return []*tg.Message{target}, nil
	}

	// Collect surrounding messages belonging to the same album (GroupedID).
	ids := make([]tg.InputMessageClass, 0, 19)
	start := msgID - 9
	if start < 1 {
		start = 1
	}
	for id := start; id <= msgID+9; id++ {
		ids = append(ids, &tg.InputMessageID{ID: id})
	}
	neighbors, err := ectx.GetMessages(sourceChatID, ids)
	if err != nil {
		return []*tg.Message{target}, nil
	}

	grouped := make([]*tg.Message, 0, 10)
	for _, m := range neighbors {
		msg, ok := m.(*tg.Message)
		if !ok || msg == nil {
			continue
		}
		if msg.GroupedID == target.GroupedID {
			grouped = append(grouped, msg)
		}
	}
	if len(grouped) == 0 {
		return []*tg.Message{target}, nil
	}
	sort.Slice(grouped, func(i, j int) bool {
		return grouped[i].ID < grouped[j].ID
	})
	return grouped, nil
}

func (b *Bot) resendTelegramMessages(taskCtx context.Context, ectx *ext.Context, chatID int64, replyToID int, msgs []*tg.Message) error {
	if len(msgs) == 0 {
		return ErrMessageNotFound
	}

	// Pure text message (no transferable media).
	if len(msgs) == 1 && !hasTransferableMedia(msgs[0].Media) {
		text, entities := TruncateUTF16(msgs[0].Message, msgs[0].Entities, 4096)
		if strings.TrimSpace(text) == "" {
			return ErrMessageNotFound
		}
		_, err := ectx.SendMessage(chatID, &tg.MessagesSendMessageRequest{
			Message:  text,
			Entities: entities,
		})
		return err
	}

	// Find first non-empty caption + entities across the group.
	var caption string
	var entities []tg.MessageEntityClass
	for _, m := range msgs {
		if strings.TrimSpace(m.Message) != "" {
			caption, entities = TruncateUTF16(m.Message, m.Entities, MaxCaptionUTF16)
			break
		}
	}

	items := make([]AlbumItem, 0, len(msgs))
	for _, m := range msgs {
		item, ok := mediaItemFromMessage(m)
		if ok {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return ErrMessageNotFound
	}

	sender := newTelegramAlbumSender(ectx, chatID, replyToID)
	err := SendAlbumWithFallback(taskCtx, sender, items, caption, entities)
	if err == nil {
		return nil
	}

	// If direct media reference failed (e.g., protected/restricted channel), re-upload locally.
	if isRestrictedOrRefError(err) {
		reItems, cleanup, dlErr := b.reuploadMessages(taskCtx, ectx, chatID, msgs)
		if cleanup != nil {
			defer cleanup()
		}
		if dlErr != nil {
			return dlErr
		}
		return SendAlbumWithFallback(taskCtx, sender, reItems, caption, entities)
	}
	return err
}

func (b *Bot) reuploadMessages(taskCtx context.Context, ectx *ext.Context, chatID int64, msgs []*tg.Message) ([]AlbumItem, func(), error) {
	taskDir, err := os.MkdirTemp(b.cfg.Runtime.TempDir, "tglink-*")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(taskDir) }

	peer, err := ectx.ResolveInputPeerById(chatID)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	up := uploader.NewUploader(ectx.Raw)

	items := make([]AlbumItem, 0, len(msgs))
	for i, m := range msgs {
		if !hasTransferableMedia(m.Media) {
			continue
		}
		destPath := filepath.Join(taskDir, fmt.Sprintf("media_%d", i))
		if _, err := ectx.DownloadMedia(m.Media, ext.DownloadOutputPath(destPath), nil); err != nil {
			b.logger.Warn("download protected media failed", "msg_id", m.ID, "err", err)
			continue
		}
		fileRef, err := up.FromPath(taskCtx, destPath)
		if err != nil {
			b.logger.Warn("reupload media failed", "msg_id", m.ID, "err", err)
			continue
		}

		var uploadReq tg.InputMediaClass
		kind := AlbumKindDocument
		switch med := m.Media.(type) {
		case *tg.MessageMediaPhoto:
			kind = AlbumKindPhotoVideo
			uploadReq = &tg.InputMediaUploadedPhoto{File: fileRef}
		case *tg.MessageMediaDocument:
			doc, ok := med.Document.(*tg.Document)
			mimeType := "application/octet-stream"
			var attrs []tg.DocumentAttributeClass
			if ok && doc != nil {
				mimeType = doc.MimeType
				attrs = doc.Attributes
				if isVideoDocument(doc) {
					kind = AlbumKindPhotoVideo
				}
			}
			uploadReq = &tg.InputMediaUploadedDocument{
				File:       fileRef,
				MimeType:   mimeType,
				Attributes: attrs,
			}
		default:
			continue
		}

		uploadedMedia, err := ectx.Raw.MessagesUploadMedia(taskCtx, &tg.MessagesUploadMediaRequest{
			Peer:  peer,
			Media: uploadReq,
		})
		if err != nil {
			b.logger.Warn("uploadMedia association failed", "msg_id", m.ID, "err", err)
			continue
		}
		if im, ok := messageMediaToInputMedia(uploadedMedia); ok {
			items = append(items, AlbumItem{Kind: kind, Media: im})
		}
	}
	if len(items) == 0 {
		cleanup()
		return nil, nil, ErrMessageNotFound
	}
	return items, cleanup, nil
}

// hasTransferableMedia returns true for photo/document media and explicitly false
// for MessageMediaWebPage so link messages with web previews are never hijacked.
func hasTransferableMedia(media tg.MessageMediaClass) bool {
	if media == nil {
		return false
	}
	switch media.(type) {
	case *tg.MessageMediaPhoto, *tg.MessageMediaDocument:
		return true
	case *tg.MessageMediaWebPage:
		return false
	default:
		return false
	}
}

func mediaItemFromMessage(m *tg.Message) (AlbumItem, bool) {
	if m == nil || !hasTransferableMedia(m.Media) {
		return AlbumItem{}, false
	}
	im, ok := messageMediaToInputMedia(m.Media)
	if !ok {
		return AlbumItem{}, false
	}
	kind := AlbumKindDocument
	switch med := m.Media.(type) {
	case *tg.MessageMediaPhoto:
		kind = AlbumKindPhotoVideo
	case *tg.MessageMediaDocument:
		if doc, ok := med.Document.(*tg.Document); ok && isVideoDocument(doc) {
			kind = AlbumKindPhotoVideo
		}
	}
	return AlbumItem{Kind: kind, Media: im}, true
}

func messageMediaToInputMedia(media tg.MessageMediaClass) (tg.InputMediaClass, bool) {
	switch med := media.(type) {
	case *tg.MessageMediaPhoto:
		photo, ok := med.Photo.(*tg.Photo)
		if !ok || photo == nil {
			return nil, false
		}
		return &tg.InputMediaPhoto{
			ID: &tg.InputPhoto{
				ID:            photo.ID,
				AccessHash:    photo.AccessHash,
				FileReference: photo.FileReference,
			},
		}, true
	case *tg.MessageMediaDocument:
		doc, ok := med.Document.(*tg.Document)
		if !ok || doc == nil {
			return nil, false
		}
		return &tg.InputMediaDocument{
			ID: &tg.InputDocument{
				ID:            doc.ID,
				AccessHash:    doc.AccessHash,
				FileReference: doc.FileReference,
			},
		}, true
	default:
		return nil, false
	}
}

func isVideoDocument(doc *tg.Document) bool {
	if doc == nil {
		return false
	}
	for _, attr := range doc.Attributes {
		if _, ok := attr.(*tg.DocumentAttributeVideo); ok {
			return true
		}
	}
	return strings.HasPrefix(strings.ToLower(doc.MimeType), "video/")
}

func isRestrictedOrRefError(err error) bool {
	if err == nil {
		return false
	}
	u := strings.ToUpper(err.Error())
	return strings.Contains(u, "FORWARDS_RESTRICTED") ||
		strings.Contains(u, "FILE_REFERENCE") ||
		strings.Contains(u, "MEDIA_EMPTY") ||
		strings.Contains(u, "MEDIA_INVALID")
}
