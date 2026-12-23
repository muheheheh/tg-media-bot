package bot

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"sort"
	"sync"
	"time"

	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"
)

const (
	MaxAlbumSize       = 10
	DefaultAlbumWindow = 700 * time.Millisecond
)

// AlbumKind separates photo/video items from document items because Telegram rejects
// mixed photo/video + document albums with MEDIA_INVALID.
type AlbumKind int

const (
	AlbumKindPhotoVideo AlbumKind = iota
	AlbumKindDocument
)

// AlbumItem represents one media item prepared for grouped or single sending.
type AlbumItem struct {
	Kind  AlbumKind
	Media tg.InputMediaClass
}

// AlbumBatch is a homogeneous slice of at most 10 AlbumItems.
type AlbumBatch struct {
	Kind  AlbumKind
	Items []AlbumItem
}

// AlbumSender abstracts Telegram single/multi-media sending for testability.
type AlbumSender interface {
	SendAlbum(ctx context.Context, items []AlbumItem, caption string, entities []tg.MessageEntityClass) error
	SendSingle(ctx context.Context, item AlbumItem, caption string, entities []tg.MessageEntityClass) error
}

// SplitAlbumBatches separates photo/video items from document items and splits each
// category into batches of at most MaxAlbumSize (10) while preserving relative order.
func SplitAlbumBatches(items []AlbumItem) []AlbumBatch {
	var visual []AlbumItem
	var docs []AlbumItem
	for _, it := range items {
		if it.Kind == AlbumKindDocument {
			docs = append(docs, it)
		} else {
			visual = append(visual, it)
		}
	}

	var batches []AlbumBatch
	for i := 0; i < len(visual); i += MaxAlbumSize {
		end := min(i+MaxAlbumSize, len(visual))
		batches = append(batches, AlbumBatch{
			Kind:  AlbumKindPhotoVideo,
			Items: visual[i:end],
		})
	}
	for i := 0; i < len(docs); i += MaxAlbumSize {
		end := min(i+MaxAlbumSize, len(docs))
		batches = append(batches, AlbumBatch{
			Kind:  AlbumKindDocument,
			Items: docs[i:end],
		})
	}
	return batches
}

// SendAlbumWithFallback sends items split into homogeneous batches (<=10 each).
// Caption and entities are attached to the first item of the first batch.
// If SendAlbum fails for any batch, it automatically degrades to sending each item individually.
func SendAlbumWithFallback(ctx context.Context, sender AlbumSender, items []AlbumItem, caption string, entities []tg.MessageEntityClass) error {
	batches := SplitAlbumBatches(items)
	if len(batches) == 0 {
		return nil
	}

	var firstErr error
	captionSent := false

	for _, batch := range batches {
		batchCaption := ""
		var batchEntities []tg.MessageEntityClass
		if !captionSent {
			batchCaption = caption
			batchEntities = entities
			captionSent = true
		}

		if len(batch.Items) == 1 {
			if err := sender.SendSingle(ctx, batch.Items[0], batchCaption, batchEntities); err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}

		if err := sender.SendAlbum(ctx, batch.Items, batchCaption, batchEntities); err != nil {
			// Automatic fallback: send each item individually.
			for i, it := range batch.Items {
				c := ""
				var ents []tg.MessageEntityClass
				if i == 0 {
					c = batchCaption
					ents = batchEntities
				}
				if sErr := sender.SendSingle(ctx, it, c, ents); sErr != nil && firstErr == nil {
					firstErr = sErr
				}
			}
		}
	}
	return firstErr
}

type tgAlbumSender struct {
	ectx      *ext.Context
	chatID    int64
	replyToID int
	markup    tg.ReplyMarkupClass
}

func newTelegramAlbumSender(ectx *ext.Context, chatID int64, replyToID int) *tgAlbumSender {
	return &tgAlbumSender{
		ectx:      ectx,
		chatID:    chatID,
		replyToID: replyToID,
	}
}

func (s *tgAlbumSender) SendAlbum(ctx context.Context, items []AlbumItem, caption string, entities []tg.MessageEntityClass) error {
	multi := make([]tg.InputSingleMedia, 0, len(items))
	for i, it := range items {
		single := tg.InputSingleMedia{
			Media:    it.Media,
			RandomID: randomInt64(),
		}
		if i == 0 && caption != "" {
			single.Message = caption
			if len(entities) > 0 {
				single.SetEntities(entities)
			}
		}
		multi = append(multi, single)
	}
	req := &tg.MessagesSendMultiMediaRequest{
		MultiMedia: multi,
	}
	if s.replyToID > 0 {
		req.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: s.replyToID}
	}
	_, err := s.ectx.SendMultiMedia(s.chatID, req)
	return err
}

func (s *tgAlbumSender) SendSingle(ctx context.Context, item AlbumItem, caption string, entities []tg.MessageEntityClass) error {
	req := &tg.MessagesSendMediaRequest{
		Media:    item.Media,
		Message:  caption,
		Entities: entities,
		RandomID: randomInt64(),
	}
	if s.replyToID > 0 {
		req.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: s.replyToID}
	}
	if s.markup != nil {
		req.ReplyMarkup = s.markup
	}
	_, err := s.ectx.SendMedia(s.chatID, req)
	return err
}

func randomInt64() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	v := int64(binary.LittleEndian.Uint64(b[:]))
	if v < 0 {
		v = -v
	}
	if v == 0 {
		return time.Now().UnixNano()
	}
	return v
}

// --- Incoming Album Collector (Debounce GroupedID) ---

type albumGroupKey struct {
	userID    int64
	groupedID int64
}

type pendingAlbum struct {
	ectx     *ext.Context
	langCode string
	msgs     []*tg.Message
	timer    *time.Timer
}

// AlbumCollector debounces incoming media messages sharing the same GroupedID
// and delivers them together in original message ID order.
type AlbumCollector struct {
	mu      sync.Mutex
	window  time.Duration
	groups  map[albumGroupKey]*pendingAlbum
	onFlush func(ectx *ext.Context, userID int64, langCode string, msgs []*tg.Message)
}

// NewAlbumCollector creates an incoming album debouncer with the given window (default 700ms).
func NewAlbumCollector(window time.Duration, onFlush func(ectx *ext.Context, userID int64, langCode string, msgs []*tg.Message)) *AlbumCollector {
	if window <= 0 {
		window = DefaultAlbumWindow
	}
	return &AlbumCollector{
		window:  window,
		groups:  make(map[albumGroupKey]*pendingAlbum),
		onFlush: onFlush,
	}
}

// Add appends a grouped message and resets its debounce timer.
func (c *AlbumCollector) Add(ectx *ext.Context, userID int64, langCode string, msg *tg.Message) {
	if msg == nil || msg.GroupedID == 0 {
		return
	}
	key := albumGroupKey{userID: userID, groupedID: msg.GroupedID}

	c.mu.Lock()
	defer c.mu.Unlock()

	grp, ok := c.groups[key]
	if !ok {
		grp = &pendingAlbum{
			ectx:     ectx,
			langCode: langCode,
			msgs:     []*tg.Message{msg},
		}
		grp.timer = time.AfterFunc(c.window, func() {
			c.flush(key)
		})
		c.groups[key] = grp
		return
	}

	if grp.langCode == "" && langCode != "" {
		grp.langCode = langCode
	}
	grp.msgs = append(grp.msgs, msg)
	grp.timer.Reset(c.window)
}

func (c *AlbumCollector) flush(key albumGroupKey) {
	c.mu.Lock()
	grp, ok := c.groups[key]
	if ok {
		delete(c.groups, key)
	}
	c.mu.Unlock()

	if !ok || len(grp.msgs) == 0 || c.onFlush == nil {
		return
	}
	sort.Slice(grp.msgs, func(i, j int) bool {
		return grp.msgs[i].ID < grp.msgs[j].ID
	})
	c.onFlush(grp.ectx, key.userID, grp.langCode, grp.msgs)
}

// Stop cancels all pending timers cleanly on shutdown.
func (c *AlbumCollector) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, grp := range c.groups {
		if grp.timer != nil {
			grp.timer.Stop()
		}
		delete(c.groups, k)
	}
}
