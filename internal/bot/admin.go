package bot

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"

	"github.com/muheheheh/tg-media-bot/internal/i18n"
	"github.com/muheheheh/tg-media-bot/internal/store"
)

const (
	adminCallbackPrefix = "admin:"

	adminActionToggleMode = "toggle_mode"
	adminActionConcDec    = "conc:-1"
	adminActionConcInc    = "conc:+1"
	adminActionCoolDec    = "cool:-5"
	adminActionCoolInc    = "cool:+5"
	adminActionRefresh    = "refresh"
)

func (b *Bot) handleAdmin(ectx *ext.Context, update *ext.Update) error {
	if !isPrivateUserMessage(update) {
		return dispatcher.EndGroups
	}
	user := update.EffectiveUser()
	if user == nil {
		return dispatcher.EndGroups
	}
	lang := b.resolveUserLang(user.ID, user.LangCode)
	msgID := update.EffectiveMessage.ID

	if !b.cfg.IsAdmin(user.ID) {
		b.sendText(ectx, user.ID, msgID, i18n.T(lang, i18n.KeyAdminNoPermission))
		return dispatcher.EndGroups
	}

	fields := strings.Fields(strings.TrimSpace(update.EffectiveMessage.Text))
	if len(fields) > 1 {
		reply := b.handleAdminSubcommand(lang, fields[1:])
		b.sendText(ectx, user.ID, msgID, reply)
		return dispatcher.EndGroups
	}

	text, markup := b.renderAdminPanel(lang)
	req := &tg.MessagesSendMessageRequest{
		Message:     text,
		NoWebpage:   true,
		ReplyMarkup: markup,
		ReplyTo:     &tg.InputReplyToMessage{ReplyToMsgID: msgID},
	}
	if _, err := ectx.SendMessage(user.ID, req); err != nil {
		b.logger.Warn("send admin panel failed", "user_id", user.ID, "err", err)
	}
	return dispatcher.EndGroups
}

func (b *Bot) handleAdminSubcommand(lang string, args []string) string {
	if len(args) != 2 {
		return i18n.T(lang, i18n.KeyAdminInvalidUsage)
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	targetID, err := strconv.ParseInt(strings.TrimSpace(args[1]), 10, 64)
	if err != nil || targetID <= 0 {
		return i18n.T(lang, i18n.KeyAdminInvalidUsage)
	}
	if b.store == nil {
		return i18n.T(lang, i18n.KeyErrGeneric)
	}

	switch sub {
	case "allow":
		_, added, err := b.store.AddAllowedUser(targetID)
		if err != nil {
			b.logger.Warn("admin allow failed", "target_id", targetID, "err", err)
			return i18n.T(lang, i18n.KeyErrGeneric)
		}
		if !added {
			return i18n.T(lang, i18n.KeyAdminAllowExists, targetID)
		}
		return i18n.T(lang, i18n.KeyAdminAllowAdded, targetID)
	case "deny":
		_, removed, err := b.store.RemoveAllowedUser(targetID)
		if err != nil {
			b.logger.Warn("admin deny failed", "target_id", targetID, "err", err)
			return i18n.T(lang, i18n.KeyErrGeneric)
		}
		if !removed {
			return i18n.T(lang, i18n.KeyAdminDenyNotFound, targetID)
		}
		return i18n.T(lang, i18n.KeyAdminDenyRemoved, targetID)
	default:
		return i18n.T(lang, i18n.KeyAdminInvalidUsage)
	}
}

func (b *Bot) handleAdminCallback(ectx *ext.Context, update *ext.Update) error {
	cbq := update.CallbackQuery
	if cbq == nil {
		return dispatcher.ContinueGroups
	}
	data := string(cbq.Data)
	if !strings.HasPrefix(data, adminCallbackPrefix) {
		return dispatcher.ContinueGroups
	}

	lang := b.userLangFromUpdate(update)
	if !b.cfg.IsAdmin(cbq.UserID) {
		_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
			QueryID: cbq.QueryID,
			Message: i18n.T(lang, i18n.KeyAdminNoPermission),
			Alert:   true,
		})
		return dispatcher.EndGroups
	}

	action := strings.TrimPrefix(data, adminCallbackPrefix)
	toastKey, err := b.applyAdminAction(action)
	if err != nil {
		b.logger.Warn("admin callback action failed", "user_id", cbq.UserID, "action", action, "err", err)
		_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
			QueryID: cbq.QueryID,
			Message: i18n.T(lang, i18n.KeyErrGeneric),
			Alert:   true,
		})
		return dispatcher.EndGroups
	}

	text, markup := b.renderAdminPanel(lang)
	editReq := &tg.MessagesEditMessageRequest{
		ID:        cbq.MsgID,
		NoWebpage: true,
	}
	editReq.SetMessage(text)
	editReq.SetReplyMarkup(markup)
	if _, err := ectx.EditMessage(cbq.UserID, editReq); err != nil && !isMessageNotModifiedError(err) {
		b.logger.Warn("edit admin panel failed", "user_id", cbq.UserID, "err", err)
	}

	_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
		QueryID: cbq.QueryID,
		Message: i18n.T(lang, toastKey),
	})
	return dispatcher.EndGroups
}

func (b *Bot) applyAdminAction(action string) (i18n.Key, error) {
	if action == adminActionRefresh {
		return i18n.KeyAdminRefreshed, nil
	}
	if b.store == nil {
		return "", fmt.Errorf("state store is not initialized")
	}

	var (
		settings store.Settings
		err      error
	)
	switch action {
	case adminActionToggleMode:
		settings, err = b.store.ToggleAccessMode()
	case adminActionConcDec:
		settings, err = b.store.AdjustMaxConcurrent(-1)
	case adminActionConcInc:
		settings, err = b.store.AdjustMaxConcurrent(1)
	case adminActionCoolDec:
		settings, err = b.store.AdjustUserCooldownSec(-5)
	case adminActionCoolInc:
		settings, err = b.store.AdjustUserCooldownSec(5)
	default:
		return "", fmt.Errorf("unknown admin action %q", action)
	}
	if err != nil {
		return "", err
	}

	b.limiter.Update(settings.MaxConcurrent, time.Duration(settings.UserCooldownSec)*time.Second)
	return i18n.KeyAdminUpdated, nil
}

func (b *Bot) currentSettings() store.Settings {
	if b.store != nil {
		return b.store.Settings()
	}
	mode := store.AccessModeOpen
	if !b.cfg.IsOpenMode() {
		mode = store.AccessModeWhitelist
	}
	return store.Settings{
		AccessMode:      mode,
		AllowedUsers:    append([]int64(nil), b.cfg.Access.AllowedUsers...),
		MaxConcurrent:   b.cfg.Runtime.MaxConcurrent,
		UserCooldownSec: b.cfg.Runtime.UserCooldownSec,
	}
}

func (b *Bot) renderAdminPanel(lang string) (string, *tg.ReplyInlineMarkup) {
	st := b.currentSettings()

	modeLabel := i18n.T(lang, i18n.KeyAdminModeOpen)
	toggleBtnText := i18n.T(lang, i18n.KeyAdminBtnSwitchWhitelist)
	if st.AccessMode == store.AccessModeWhitelist {
		modeLabel = i18n.T(lang, i18n.KeyAdminModeWhitelist)
		toggleBtnText = i18n.T(lang, i18n.KeyAdminBtnSwitchOpen)
	}

	text := i18n.T(
		lang,
		i18n.KeyAdminStatus,
		modeLabel,
		len(st.AllowedUsers),
		st.MaxConcurrent,
		st.UserCooldownSec,
		b.cfg.Runtime.MaxFileSizeMB,
		b.limiter.ActiveCount(),
		b.cache.Len(),
	)

	markup := &tg.ReplyInlineMarkup{
		Rows: []tg.KeyboardButtonRow{
			{
				Buttons: []tg.KeyboardButtonClass{
					&tg.KeyboardButtonCallback{
						Text: toggleBtnText,
						Data: []byte(adminCallbackPrefix + adminActionToggleMode),
					},
				},
			},
			{
				Buttons: []tg.KeyboardButtonClass{
					&tg.KeyboardButtonCallback{
						Text: i18n.T(lang, i18n.KeyAdminBtnConcDec),
						Data: []byte(adminCallbackPrefix + adminActionConcDec),
					},
					&tg.KeyboardButtonCallback{
						Text: i18n.T(lang, i18n.KeyAdminBtnConcInc),
						Data: []byte(adminCallbackPrefix + adminActionConcInc),
					},
				},
			},
			{
				Buttons: []tg.KeyboardButtonClass{
					&tg.KeyboardButtonCallback{
						Text: i18n.T(lang, i18n.KeyAdminBtnCoolDec),
						Data: []byte(adminCallbackPrefix + adminActionCoolDec),
					},
					&tg.KeyboardButtonCallback{
						Text: i18n.T(lang, i18n.KeyAdminBtnCoolInc),
						Data: []byte(adminCallbackPrefix + adminActionCoolInc),
					},
				},
			},
			{
				Buttons: []tg.KeyboardButtonClass{
					&tg.KeyboardButtonCallback{
						Text: i18n.T(lang, i18n.KeyAdminBtnRefresh),
						Data: []byte(adminCallbackPrefix + adminActionRefresh),
					},
				},
			},
		},
	}
	return text, markup
}

func isMessageNotModifiedError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToUpper(err.Error()), "MESSAGE_NOT_MODIFIED")
}
