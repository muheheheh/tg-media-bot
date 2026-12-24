package bot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
	"github.com/muheheheh/tg-media-bot/internal/i18n"
	"github.com/muheheheh/tg-media-bot/internal/media"
)

const (
	audioCallbackPrefix = "audio:"

	// Telegram photo dimension & size constraints.
	MaxPhotoDimensionSum = 10000
	MaxPhotoAspectRatio  = 20.0
	MaxPhotoSizeBytes    = 10 * 1024 * 1024

	// Telegram video thumbnail constraints.
	MaxThumbSide      = 320
	MaxThumbSizeBytes = 200 * 1024

	// WebP to JPEG conversion quality.
	JPEGQuality = 92
)

var (
	telegramImageConstraints = media.ImageConstraints{
		MaxDimensionSum:   MaxPhotoDimensionSum,
		MaxAspectRatio:    MaxPhotoAspectRatio,
		MaxSizeBytes:      MaxPhotoSizeBytes,
		JPEGQuality:       JPEGQuality,
		ConvertWebPToJPEG: true,
		DocumentFormats:   []string{"heic", "avif"},
	}

	telegramThumbConstraints = media.ThumbConstraints{
		MaxSide:      MaxThumbSide,
		MaxSizeBytes: MaxThumbSizeBytes,
	}
)

func buildAudioCallbackData(platform, postID string) string {
	return audioCallbackPrefix + platform + ":" + postID
}

func parseAudioCallbackData(data string) (platform, postID string, ok bool) {
	if !strings.HasPrefix(data, audioCallbackPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(data, audioCallbackPrefix)
	platform, postID, found := strings.Cut(rest, ":")
	if !found || strings.TrimSpace(platform) == "" || strings.TrimSpace(postID) == "" {
		return "", "", false
	}
	return platform, postID, true
}

func (b *Bot) handleExtractMessage(ectx *ext.Context, update *ext.Update, extImpl extractor.Extractor, text string) {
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

		var statusMsgID int
		progress := NewProgressTracker(DefaultProgressInterval, func(ctx context.Context, msg string) error {
			if statusMsgID == 0 {
				sent, err := ectx.SendMessage(chatID, &tg.MessagesSendMessageRequest{
					Message:   msg,
					NoWebpage: true,
					ReplyTo:   &tg.InputReplyToMessage{ReplyToMsgID: replyToID},
				})
				if err != nil {
					return err
				}
				if sent != nil {
					statusMsgID = sent.ID
				}
				return nil
			}
			_, err := ectx.EditMessage(chatID, &tg.MessagesEditMessageRequest{
				ID:        statusMsgID,
				Message:   msg,
				NoWebpage: true,
			})
			return err
		})

		displayName := extImpl.DisplayName()
		if displayName == "" {
			displayName = extImpl.Name()
		}
		progress.Force(taskCtx, i18n.T(lang, i18n.KeyProgressParsing, displayName))

		if err := b.processExtractedPost(taskCtx, ectx, chatID, replyToID, lang, extImpl, text, progress); err != nil {
			b.logger.Warn("platform extraction failed", "platform", extImpl.Name(), "user_id", chatID, "err", err)
			progress.Force(taskCtx, "❌ "+FormatFriendlyError(lang, err))
			return
		}

		if statusMsgID != 0 {
			_ = ectx.DeleteMessages(chatID, []int{statusMsgID})
		}
	}()
}

func (b *Bot) processExtractedPost(
	taskCtx context.Context,
	ectx *ext.Context,
	chatID int64,
	replyToID int,
	lang string,
	extImpl extractor.Extractor,
	input string,
	progress *ProgressTracker,
) error {
	ref, err := extImpl.Resolve(taskCtx, input)
	if err != nil {
		return err
	}

	cacheKey := ref.CacheKey()
	if cacheKey != "" {
		if cached, ok := b.cache.Get(cacheKey); ok && len(cached.Items) > 0 {
			if err := b.sendCachedPost(taskCtx, ectx, chatID, replyToID, lang, cached); err == nil {
				return nil
			} else {
				b.logger.Info("cached media resend failed, invalidating cache", "key", cacheKey, "err", err)
				b.cache.Delete(cacheKey)
			}
		}
	}

	post, err := extImpl.Extract(taskCtx, ref.PostID)
	if err != nil {
		return err
	}
	if post == nil || len(post.Items) == 0 {
		return extractor.ErrEmptyMedia
	}
	if post.Platform == "" {
		post.Platform = extImpl.Name()
	}
	if post.PostID == "" {
		post.PostID = ref.PostID
	}

	taskDir, err := os.MkdirTemp(b.cfg.Runtime.TempDir, post.Platform+"-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(taskDir)

	peer, err := ectx.ResolveInputPeerById(chatID)
	if err != nil {
		return err
	}

	total := len(post.Items)
	up := uploader.NewUploader(ectx.Raw)
	albumItems := make([]AlbumItem, 0, total)
	cachedRefs := make([]CachedMediaRef, 0, total)
	failedCount := 0

	for idx, item := range post.Items {
		progress.Update(taskCtx, i18n.T(lang, i18n.KeyProgressDownloading, idx+1, total))

		baseName := fmt.Sprintf("item_%02d", idx+1)
		headers := post.ItemHeaders(item)
		localPath, mimeType, dlErr := media.DownloadFile(taskCtx, b.httpClient, item.URLs, taskDir, baseName, media.DownloadOptions{
			Headers:  headers,
			MaxBytes: b.cfg.MaxFileSizeBytes(),
		})
		if dlErr != nil {
			b.logger.Warn("media item download failed", "platform", post.Platform, "post_id", post.PostID, "index", idx, "err", dlErr)
			failedCount++
			continue
		}

		progress.Update(taskCtx, i18n.T(lang, i18n.KeyProgressUploading, idx+1, total))

		albumItem, cachedRef, upErr := b.uploadExtractedItem(taskCtx, ectx, peer, up, item, headers, localPath, mimeType, taskDir, baseName)
		if upErr != nil {
			b.logger.Warn("media item upload failed", "platform", post.Platform, "post_id", post.PostID, "index", idx, "err", upErr)
			failedCount++
			continue
		}
		albumItems = append(albumItems, albumItem)
		cachedRefs = append(cachedRefs, cachedRef)
	}

	if len(albumItems) == 0 {
		return fmt.Errorf("all %d media items failed to download/upload", total)
	}

	sentCount := len(albumItems)
	caption := BuildPostCaption(lang, post.Author, post.Desc, post.CanonicalURL, sentCount, total, failedCount)
	markup := buildPostKeyboard(lang, post.Platform, post.PostID, post.Audio != nil)

	if err := b.sendExtractedMediaAndButtons(taskCtx, ectx, chatID, replyToID, lang, albumItems, caption, post.Audio, markup); err != nil {
		return err
	}

	// Cache only complete results so subsequent requests get full media immediately.
	if failedCount == 0 && len(cachedRefs) > 0 {
		var cachedAudio *extractor.AudioInfo
		if post.Audio != nil {
			a := *post.Audio
			a.URLs = append([]string(nil), post.Audio.URLs...)
			a.Headers = post.AudioHeaders()
			cachedAudio = &a
		}
		b.cache.Set(CacheKey(post.Platform, post.PostID), &CachedPost{
			Platform:     post.Platform,
			PostID:       post.PostID,
			Author:       post.Author,
			Desc:         post.Desc,
			Caption:      caption,
			CanonicalURL: post.CanonicalURL,
			Audio:        cachedAudio,
			Items:        cachedRefs,
		})
	}
	return nil
}

func (b *Bot) uploadExtractedItem(
	ctx context.Context,
	ectx *ext.Context,
	peer tg.InputPeerClass,
	up *uploader.Uploader,
	item extractor.MediaItem,
	headers map[string]string,
	localPath string,
	mimeType string,
	taskDir string,
	baseName string,
) (AlbumItem, CachedMediaRef, error) {
	if item.Type == extractor.MediaTypeImage {
		processed, err := media.ProcessImage(localPath, taskDir, telegramImageConstraints)
		if err != nil {
			return AlbumItem{}, CachedMediaRef{}, err
		}
		fileRef, err := up.FromPath(ctx, processed.Path)
		if err != nil {
			return AlbumItem{}, CachedMediaRef{}, err
		}

		var uploadMedia tg.InputMediaClass
		kind := AlbumKindPhotoVideo
		cacheKind := CachedKindPhoto

		if processed.AsDocument {
			kind = AlbumKindDocument
			cacheKind = CachedKindDocument
			uploadMedia = &tg.InputMediaUploadedDocument{
				File:      fileRef,
				MimeType:  processed.MimeType,
				ForceFile: true,
				Attributes: []tg.DocumentAttributeClass{
					&tg.DocumentAttributeFilename{FileName: processed.Filename},
				},
			}
		} else {
			uploadMedia = &tg.InputMediaUploadedPhoto{
				File: fileRef,
			}
		}

		res, err := ectx.Raw.MessagesUploadMedia(ctx, &tg.MessagesUploadMediaRequest{
			Peer:  peer,
			Media: uploadMedia,
		})
		if err != nil {
			return AlbumItem{}, CachedMediaRef{}, err
		}
		im, ref, ok := extractMediaAndCacheRef(res, cacheKind)
		if !ok {
			return AlbumItem{}, CachedMediaRef{}, fmt.Errorf("unexpected uploadMedia response")
		}
		return AlbumItem{Kind: kind, Media: im}, ref, nil
	}

	// Video (regular video or Live Photo clip).
	fileRef, err := up.FromPath(ctx, localPath)
	if err != nil {
		return AlbumItem{}, CachedMediaRef{}, err
	}

	if mimeType == "" || mimeType == "application/octet-stream" {
		mimeType = "video/mp4"
	}

	attrs := []tg.DocumentAttributeClass{
		&tg.DocumentAttributeVideo{
			SupportsStreaming: true,
			Duration:          float64(media.MsToSeconds(item.DurationMs)),
			W:                 item.Width,
			H:                 item.Height,
		},
		&tg.DocumentAttributeFilename{FileName: filepath.Base(localPath)},
	}

	docReq := &tg.InputMediaUploadedDocument{
		File:       fileRef,
		MimeType:   mimeType,
		Attributes: attrs,
	}

	// Prepare and attach Telegram-compliant JPEG cover thumbnail (<=320px, <=200KB).
	if len(item.CoverURLs) > 0 {
		if thumbPath, err := media.PrepareThumbnail(ctx, b.httpClient, item.CoverURLs, headers, taskDir, baseName, telegramThumbConstraints); err == nil {
			if thumbRef, err := up.FromPath(ctx, thumbPath); err == nil {
				docReq.SetThumb(thumbRef)
			}
		}
	}

	res, err := ectx.Raw.MessagesUploadMedia(ctx, &tg.MessagesUploadMediaRequest{
		Peer:  peer,
		Media: docReq,
	})
	if err != nil {
		return AlbumItem{}, CachedMediaRef{}, err
	}
	im, ref, ok := extractMediaAndCacheRef(res, CachedKindVideo)
	if !ok {
		return AlbumItem{}, CachedMediaRef{}, fmt.Errorf("unexpected video uploadMedia response")
	}
	return AlbumItem{Kind: AlbumKindPhotoVideo, Media: im}, ref, nil
}

func (b *Bot) sendCachedPost(ctx context.Context, ectx *ext.Context, chatID int64, replyToID int, lang string, cached *CachedPost) error {
	items := make([]AlbumItem, 0, len(cached.Items))
	for _, ref := range cached.Items {
		im := cachedRefToInputMedia(ref)
		if im == nil {
			continue
		}
		kind := AlbumKindPhotoVideo
		if ref.Kind == CachedKindDocument {
			kind = AlbumKindDocument
		}
		items = append(items, AlbumItem{Kind: kind, Media: im})
	}
	if len(items) == 0 {
		return extractor.ErrEmptyMedia
	}
	caption := cached.Caption
	if cached.Author != "" || cached.Desc != "" || cached.CanonicalURL != "" {
		caption = BuildPostCaption(lang, cached.Author, cached.Desc, cached.CanonicalURL, len(items), len(items), 0)
	}
	markup := buildPostKeyboard(lang, cached.Platform, cached.PostID, cached.Audio != nil)
	return b.sendExtractedMediaAndButtons(ctx, ectx, chatID, replyToID, lang, items, caption, cached.Audio, markup)
}

func (b *Bot) sendExtractedMediaAndButtons(
	ctx context.Context,
	ectx *ext.Context,
	chatID int64,
	replyToID int,
	lang string,
	items []AlbumItem,
	caption string,
	audio *extractor.AudioInfo,
	markup tg.ReplyMarkupClass,
) error {
	sender := newTelegramAlbumSender(ectx, chatID, replyToID)
	if len(items) == 1 {
		sender.markup = markup
		return SendAlbumWithFallback(ctx, sender, items, caption, nil)
	}

	if err := SendAlbumWithFallback(ctx, sender, items, caption, nil); err != nil {
		return err
	}

	// Telegram SendMultiMedia does not accept inline keyboards directly on albums,
	// so send a compact audio bar below multi-item posts only when audio is available.
	if markup != nil {
		_, _ = ectx.SendMessage(chatID, &tg.MessagesSendMessageRequest{
			Message:     formatAudioBarLabel(lang, audio),
			NoWebpage:   true,
			ReplyMarkup: markup,
		})
	}
	return nil
}

func formatAudioBarLabel(lang string, audio *extractor.AudioInfo) string {
	if audio != nil {
		title := strings.TrimSpace(audio.Title)
		author := strings.TrimSpace(audio.Author)
		switch {
		case title != "" && author != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(author)):
			return fmt.Sprintf("🎵 %s - %s", title, author)
		case title != "":
			return fmt.Sprintf("🎵 %s", title)
		case author != "":
			return fmt.Sprintf("🎵 %s", author)
		}
	}
	return i18n.T(lang, i18n.KeyBtnExtractAudio)
}

func buildPostKeyboard(lang, platform, postID string, hasAudio bool) tg.ReplyMarkupClass {
	if !hasAudio || platform == "" || postID == "" {
		return nil
	}
	return &tg.ReplyInlineMarkup{
		Rows: []tg.KeyboardButtonRow{
			{
				Buttons: []tg.KeyboardButtonClass{
					&tg.KeyboardButtonCallback{
						Text: i18n.T(lang, i18n.KeyBtnExtractAudio),
						Data: []byte(buildAudioCallbackData(platform, postID)),
					},
				},
			},
		},
	}
}

func (b *Bot) handleAudioCallback(ectx *ext.Context, update *ext.Update) error {
	cbq := update.CallbackQuery
	if cbq == nil {
		return dispatcher.ContinueGroups
	}
	platform, postID, ok := parseAudioCallbackData(string(cbq.Data))
	if !ok {
		return dispatcher.ContinueGroups
	}

	userID := cbq.UserID
	lang := b.userLangFromUpdate(update)

	if !b.isUserAllowed(userID) {
		_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
			QueryID: cbq.QueryID,
			Message: i18n.T(lang, i18n.KeyPermissionDenied),
			Alert:   true,
		})
		return dispatcher.EndGroups
	}

	release, err := b.limiter.Acquire(userID)
	if err != nil {
		_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
			QueryID: cbq.QueryID,
			Message: FormatFriendlyError(lang, err),
			Alert:   true,
		})
		return dispatcher.EndGroups
	}

	_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
		QueryID: cbq.QueryID,
		Message: i18n.T(lang, i18n.KeyAudioExtracting),
	})

	go func() {
		defer release()

		taskCtx, cancel := context.WithTimeout(b.baseCtx, b.cfg.TaskTimeout())
		defer cancel()

		if err := b.sendPostAudio(taskCtx, ectx, userID, platform, postID); err != nil {
			b.logger.Warn("audio extraction failed", "platform", platform, "user_id", userID, "post_id", postID, "err", err)
			b.sendText(ectx, userID, 0, "❌ "+FormatFriendlyError(lang, err))
		}
	}()

	return dispatcher.EndGroups
}

func (b *Bot) sendPostAudio(ctx context.Context, ectx *ext.Context, chatID int64, platform, postID string) error {
	var (
		audio   *extractor.AudioInfo
		headers map[string]string
	)
	if cached, ok := b.cache.Get(CacheKey(platform, postID)); ok && cached.Audio != nil {
		audio = cached.Audio
		headers = audio.Headers
	}
	if audio == nil {
		post, err := b.registry.ExtractByID(ctx, platform, postID)
		if err != nil {
			return err
		}
		audio = post.Audio
		headers = post.AudioHeaders()
	}
	if audio == nil || len(audio.URLs) == 0 {
		return extractor.ErrEmptyMedia
	}

	taskDir, err := os.MkdirTemp(b.cfg.Runtime.TempDir, platform+"-audio-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(taskDir)

	localPath, mimeType, err := media.DownloadFile(ctx, b.httpClient, audio.URLs, taskDir, "bgm_"+postID, media.DownloadOptions{
		Headers:  headers,
		MaxBytes: b.cfg.MaxFileSizeBytes(),
	})
	if err != nil {
		return err
	}
	if mimeType == "" || mimeType == "application/octet-stream" {
		mimeType = "audio/mpeg"
	}

	up := uploader.NewUploader(ectx.Raw)
	fileRef, err := up.FromPath(ctx, localPath)
	if err != nil {
		return err
	}

	audioAttr := &tg.DocumentAttributeAudio{}
	if audio.Title != "" {
		audioAttr.SetTitle(audio.Title)
	}
	if audio.Author != "" {
		audioAttr.SetPerformer(audio.Author)
	}

	_, err = ectx.SendMedia(chatID, &tg.MessagesSendMediaRequest{
		Media: &tg.InputMediaUploadedDocument{
			File:     fileRef,
			MimeType: mimeType,
			Attributes: []tg.DocumentAttributeClass{
				audioAttr,
				&tg.DocumentAttributeFilename{FileName: filepath.Base(localPath)},
			},
		},
		RandomID: randomInt64(),
	})
	return err
}

func extractMediaAndCacheRef(media tg.MessageMediaClass, kind CachedMediaKind) (tg.InputMediaClass, CachedMediaRef, bool) {
	switch med := media.(type) {
	case *tg.MessageMediaPhoto:
		photo, ok := med.Photo.(*tg.Photo)
		if !ok || photo == nil {
			return nil, CachedMediaRef{}, false
		}
		ref := CachedMediaRef{
			Kind:          CachedKindPhoto,
			ID:            photo.ID,
			AccessHash:    photo.AccessHash,
			FileReference: append([]byte(nil), photo.FileReference...),
		}
		return cachedRefToInputMedia(ref), ref, true
	case *tg.MessageMediaDocument:
		doc, ok := med.Document.(*tg.Document)
		if !ok || doc == nil {
			return nil, CachedMediaRef{}, false
		}
		if kind == "" {
			kind = CachedKindDocument
		}
		ref := CachedMediaRef{
			Kind:          kind,
			ID:            doc.ID,
			AccessHash:    doc.AccessHash,
			FileReference: append([]byte(nil), doc.FileReference...),
		}
		return cachedRefToInputMedia(ref), ref, true
	default:
		return nil, CachedMediaRef{}, false
	}
}

func cachedRefToInputMedia(ref CachedMediaRef) tg.InputMediaClass {
	switch ref.Kind {
	case CachedKindPhoto:
		return &tg.InputMediaPhoto{
			ID: &tg.InputPhoto{
				ID:            ref.ID,
				AccessHash:    ref.AccessHash,
				FileReference: ref.FileReference,
			},
		}
	case CachedKindVideo, CachedKindDocument:
		return &tg.InputMediaDocument{
			ID: &tg.InputDocument{
				ID:            ref.ID,
				AccessHash:    ref.AccessHash,
				FileReference: ref.FileReference,
			},
		}
	default:
		return nil
	}
}
