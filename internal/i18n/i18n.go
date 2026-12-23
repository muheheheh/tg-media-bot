package i18n

import (
	"fmt"
	"strings"
)

const (
	// LangEN is the default English locale.
	LangEN = "en"
	// LangZhTW is the zh-TW locale.
	LangZhTW = "zh-TW"
)

// Key identifies a localized user-facing message template.
type Key string

const (
	KeyStart            Key = "start"
	KeyHelp             Key = "help"
	KeyFallbackGuide    Key = "fallback_guide"
	KeyPermissionDenied Key = "permission_denied"

	KeyProgressParsing     Key = "progress_parsing"
	KeyProgressDownloading Key = "progress_downloading"
	KeyProgressUploading   Key = "progress_uploading"

	KeyCaptionAuthor  Key = "caption_author"
	KeyCaptionSource  Key = "caption_source"
	KeyCaptionPartial Key = "caption_partial"
	KeyActionsLabel   Key = "actions_label"

	KeyBtnExtractAudio Key = "btn_extract_audio"
	KeyBtnSource       Key = "btn_source"
	KeyAudioExtracting Key = "audio_extracting"

	KeyErrUnsupportedLive       Key = "err_unsupported_live"
	KeyErrUnsupportedUser       Key = "err_unsupported_user"
	KeyErrUnsupportedCollection Key = "err_unsupported_collection"
	KeyErrUnsupportedStory      Key = "err_unsupported_story"
	KeyErrUnsupportedLink       Key = "err_unsupported_link"
	KeyErrCooldown              Key = "err_cooldown"
	KeyErrUserBusy              Key = "err_user_busy"
	KeyErrServerBusy            Key = "err_server_busy"
	KeyErrPrivateAccessDenied   Key = "err_private_access_denied"
	KeyErrMessageNotFound       Key = "err_message_not_found"
	KeyErrPostNotFound          Key = "err_post_not_found"
	KeyErrEmptyMedia            Key = "err_empty_media"
	KeyErrParseFailed           Key = "err_parse_failed"
	KeyErrFileTooLarge          Key = "err_file_too_large"
	KeyErrTimeout               Key = "err_timeout"
	KeyErrCanceled              Key = "err_canceled"
	KeyErrFloodWait             Key = "err_flood_wait"
	KeyErrChannelAccess         Key = "err_channel_access"
	KeyErrMessageDeleted        Key = "err_message_deleted"
	KeyErrPhotoDimensions       Key = "err_photo_dimensions"
	KeyErrGeneric               Key = "err_generic"

	KeyLangPrompt  Key = "lang_prompt"
	KeyLangUpdated Key = "lang_updated"
	KeyLangNameEN  Key = "lang_name_en"
	KeyLangNameTW  Key = "lang_name_zh_tw"

	KeyAdminStatus             Key = "admin_status"
	KeyAdminModeOpen           Key = "admin_mode_open"
	KeyAdminModeWhitelist      Key = "admin_mode_whitelist"
	KeyAdminBtnSwitchWhitelist Key = "admin_btn_switch_whitelist"
	KeyAdminBtnSwitchOpen      Key = "admin_btn_switch_open"
	KeyAdminBtnConcDec         Key = "admin_btn_conc_dec"
	KeyAdminBtnConcInc         Key = "admin_btn_conc_inc"
	KeyAdminBtnCoolDec         Key = "admin_btn_cool_dec"
	KeyAdminBtnCoolInc         Key = "admin_btn_cool_inc"
	KeyAdminBtnRefresh         Key = "admin_btn_refresh"
	KeyAdminRefreshed          Key = "admin_refreshed"
	KeyAdminUpdated            Key = "admin_updated"
	KeyAdminAllowAdded         Key = "admin_allow_added"
	KeyAdminAllowExists        Key = "admin_allow_exists"
	KeyAdminDenyRemoved        Key = "admin_deny_removed"
	KeyAdminDenyNotFound       Key = "admin_deny_not_found"
	KeyAdminInvalidUsage       Key = "admin_invalid_usage"
	KeyAdminNoPermission       Key = "admin_no_permission"
)

var allKeys = []Key{
	KeyStart,
	KeyHelp,
	KeyFallbackGuide,
	KeyPermissionDenied,
	KeyProgressParsing,
	KeyProgressDownloading,
	KeyProgressUploading,
	KeyCaptionAuthor,
	KeyCaptionSource,
	KeyCaptionPartial,
	KeyActionsLabel,
	KeyBtnExtractAudio,
	KeyBtnSource,
	KeyAudioExtracting,
	KeyErrUnsupportedLive,
	KeyErrUnsupportedUser,
	KeyErrUnsupportedCollection,
	KeyErrUnsupportedStory,
	KeyErrUnsupportedLink,
	KeyErrCooldown,
	KeyErrUserBusy,
	KeyErrServerBusy,
	KeyErrPrivateAccessDenied,
	KeyErrMessageNotFound,
	KeyErrPostNotFound,
	KeyErrEmptyMedia,
	KeyErrParseFailed,
	KeyErrFileTooLarge,
	KeyErrTimeout,
	KeyErrCanceled,
	KeyErrFloodWait,
	KeyErrChannelAccess,
	KeyErrMessageDeleted,
	KeyErrPhotoDimensions,
	KeyErrGeneric,
	KeyLangPrompt,
	KeyLangUpdated,
	KeyLangNameEN,
	KeyLangNameTW,
	KeyAdminStatus,
	KeyAdminModeOpen,
	KeyAdminModeWhitelist,
	KeyAdminBtnSwitchWhitelist,
	KeyAdminBtnSwitchOpen,
	KeyAdminBtnConcDec,
	KeyAdminBtnConcInc,
	KeyAdminBtnCoolDec,
	KeyAdminBtnCoolInc,
	KeyAdminBtnRefresh,
	KeyAdminRefreshed,
	KeyAdminUpdated,
	KeyAdminAllowAdded,
	KeyAdminAllowExists,
	KeyAdminDenyRemoved,
	KeyAdminDenyNotFound,
	KeyAdminInvalidUsage,
	KeyAdminNoPermission,
}

var catalogs = map[string]map[Key]string{
	LangEN:   messagesEN,
	LangZhTW: messagesZhTW,
}

// AllKeys returns all registered translation keys.
func AllKeys() []Key {
	out := make([]Key, len(allKeys))
	copy(out, allKeys)
	return out
}

// IsSupported reports whether lang is a supported locale identifier.
func IsSupported(lang string) bool {
	return lang == LangEN || lang == LangZhTW
}

// ResolveLang determines the effective language for a user.
// Priority:
//  1. Explicitly stored user preference (if supported).
//  2. Telegram user LangCode starting with "zh" -> zh-TW.
//  3. Fallback to English (en).
func ResolveLang(storedLang, tgLangCode string) string {
	if IsSupported(storedLang) {
		return storedLang
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(tgLangCode)), "zh") {
		return LangZhTW
	}
	return LangEN
}

// T renders the localized string for key in lang, formatting args if provided.
func T(lang string, key Key, args ...any) string {
	cat, ok := catalogs[lang]
	if !ok {
		cat = messagesEN
	}
	tmpl, ok := cat[key]
	if !ok {
		tmpl = messagesEN[key]
	}
	if len(args) == 0 {
		return tmpl
	}
	return fmt.Sprintf(tmpl, args...)
}
