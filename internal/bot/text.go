package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/gotd/td/tg"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
	"github.com/muheheheh/tg-media-bot/internal/media"
)

const (
	MaxCaptionUTF16       = 1024
	MaxPostDescUTF16      = 950
	ellipsisUTF16CodeUnit = 1
)

// UTF16Len returns the length of s in UTF-16 code units (Telegram's offset/length unit).
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// TruncateUTF16 truncates text to at most maxUnits UTF-16 code units without splitting
// any rune/emoji surrogate pair, and clips or drops MessageEntityClass values so none
// extend past the truncated text.
func TruncateUTF16(text string, entities []tg.MessageEntityClass, maxUnits int) (string, []tg.MessageEntityClass) {
	if maxUnits <= 0 {
		return "", nil
	}
	total := UTF16Len(text)
	if total <= maxUnits {
		return text, clipEntities(entities, total)
	}

	budget := maxUnits
	appendEllipsis := false
	if maxUnits > ellipsisUTF16CodeUnit {
		budget = maxUnits - ellipsisUTF16CodeUnit
		appendEllipsis = true
	}

	units := 0
	cutIdx := 0
	for i, r := range text {
		rUnits := 1
		if r > 0xFFFF {
			rUnits = 2
		}
		if units+rUnits > budget {
			break
		}
		units += rUnits
		cutIdx = i + len(string(r))
	}

	out := text[:cutIdx]
	if appendEllipsis {
		out += "…"
		units += ellipsisUTF16CodeUnit
	}
	return out, clipEntities(entities, units)
}

func clipEntities(entities []tg.MessageEntityClass, maxUnits int) []tg.MessageEntityClass {
	if len(entities) == 0 || maxUnits <= 0 {
		return nil
	}
	out := make([]tg.MessageEntityClass, 0, len(entities))
	for _, e := range entities {
		if e == nil {
			continue
		}
		offset := e.GetOffset()
		length := e.GetLength()
		if offset < 0 || length <= 0 || offset >= maxUnits {
			continue
		}
		newLen := length
		if offset+newLen > maxUnits {
			newLen = maxUnits - offset
		}
		if newLen <= 0 {
			continue
		}
		if newLen == length {
			out = append(out, e)
			continue
		}
		if cloned := cloneEntityWithLength(e, offset, newLen); cloned != nil {
			out = append(out, cloned)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneEntityWithLength(e tg.MessageEntityClass, offset, length int) tg.MessageEntityClass {
	switch v := e.(type) {
	case *tg.MessageEntityMention:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityHashtag:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityBotCommand:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityURL:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityEmail:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityBold:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityItalic:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityCode:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityPre:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityTextURL:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityMentionName:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityPhone:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityCashtag:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityUnderline:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityStrike:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityBlockquote:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntitySpoiler:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	case *tg.MessageEntityCustomEmoji:
		cp := *v
		cp.Offset, cp.Length = offset, length
		return &cp
	default:
		// Ensure utf16 package is kept in sync with UTF-16 boundary checks.
		_ = utf16.IsSurrogate
		return nil
	}
}

// BuildPostCaption constructs the caption with author, UTF-16 truncated description,
// canonical URL, and optional partial failure summary.
func BuildPostCaption(author, desc, canonicalURL string, sent, total, failed int) string {
	var parts []string
	if strings.TrimSpace(author) != "" {
		parts = append(parts, "Author: "+strings.TrimSpace(author))
	}
	if strings.TrimSpace(desc) != "" {
		truncatedDesc, _ := TruncateUTF16(strings.TrimSpace(desc), nil, MaxPostDescUTF16)
		parts = append(parts, truncatedDesc)
	}
	if strings.TrimSpace(canonicalURL) != "" {
		parts = append(parts, "Source: "+strings.TrimSpace(canonicalURL))
	}
	if failed > 0 && total > 0 {
		parts = append(parts, fmt.Sprintf("⚠️ Sent %d/%d (%d failed)", sent, total, failed))
	}
	caption := strings.Join(parts, "\n")
	caption, _ = TruncateUTF16(caption, nil, MaxCaptionUTF16)
	return caption
}

// FormatFriendlyError converts internal/network/Telegram errors into clean
// messages suitable for end users (raw errors should only be written to logs).
func FormatFriendlyError(err error) string {
	if err == nil {
		return ""
	}

	var unsup *extractor.UnsupportedLinkError
	if errors.As(err, &unsup) && strings.TrimSpace(unsup.Reason) != "" {
		return unsup.Reason
	}

	var cd *CooldownError
	if errors.As(err, &cd) {
		secs := int(cd.Remaining.Seconds())
		if secs < 1 {
			secs = 1
		}
		return fmt.Sprintf("Too many requests. Please wait %d seconds and try again.", secs)
	}

	switch {
	case errors.Is(err, ErrUserBusy):
		return "You already have an active task. Please wait for it to finish."
	case errors.Is(err, ErrServerBusy):
		return "The processing queue is currently full. Please try again later."
	case errors.Is(err, ErrPrivateAccessDenied):
		return "Only current members of this private channel or group can relay this link."
	case errors.Is(err, ErrMessageNotFound):
		return "Telegram message not found. Please check the link or bot permissions."
	case errors.Is(err, extractor.ErrUnsupportedLink):
		return "This link type is not supported."
	case errors.Is(err, extractor.ErrNotFound):
		return "Post not found. It may have been deleted, set to private, or the link is invalid."
	case errors.Is(err, extractor.ErrEmptyMedia):
		return "No downloadable photos or videos found in this post."
	case errors.Is(err, extractor.ErrParseFailed):
		return "Failed to parse the link. Please try again later."
	case errors.Is(err, media.ErrFileTooLarge):
		return "File exceeds the 500 MB single-file limit."
	case errors.Is(err, context.DeadlineExceeded):
		return "Request timed out. Please try again later."
	case errors.Is(err, context.Canceled):
		return "Task was canceled."
	}

	msg := strings.ToUpper(err.Error())
	switch {
	case strings.Contains(msg, "FLOOD_WAIT"):
		return "Telegram rate limit hit. Please try again later."
	case strings.Contains(msg, "CHANNEL_PRIVATE"), strings.Contains(msg, "CHAT_ADMIN_REQUIRED"), strings.Contains(msg, "USER_NOT_PARTICIPANT"):
		return "The bot cannot access this channel or group. Please verify it is public or properly authorized."
	case strings.Contains(msg, "MESSAGE_ID_INVALID"), strings.Contains(msg, "MSG_ID_INVALID"):
		return "Message does not exist or has been deleted."
	case strings.Contains(msg, "PHOTO_INVALID_DIMENSIONS"):
		return "Image dimensions exceed Telegram limits."
	default:
		return "Processing failed. Please try again later."
	}
}
