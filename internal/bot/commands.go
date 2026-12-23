package bot

import (
	"strings"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"

	"github.com/muheheheh/tg-media-bot/internal/i18n"
)

const langCallbackPrefix = "lang:"

func (b *Bot) handleStart(ectx *ext.Context, update *ext.Update) error {
	if !isPrivateUserMessage(update) {
		return dispatcher.EndGroups
	}
	user := update.EffectiveUser()
	if user == nil {
		return dispatcher.EndGroups
	}
	lang := b.resolveUserLang(user.ID, user.LangCode)
	if !b.isUserAllowed(user.ID) {
		b.sendText(ectx, user.ID, update.EffectiveMessage.ID, i18n.T(lang, i18n.KeyPermissionDenied))
		return dispatcher.EndGroups
	}
	b.sendText(ectx, user.ID, update.EffectiveMessage.ID, i18n.T(lang, i18n.KeyStart))
	return dispatcher.EndGroups
}

func (b *Bot) handleHelp(ectx *ext.Context, update *ext.Update) error {
	if !isPrivateUserMessage(update) {
		return dispatcher.EndGroups
	}
	user := update.EffectiveUser()
	if user == nil {
		return dispatcher.EndGroups
	}
	lang := b.resolveUserLang(user.ID, user.LangCode)
	if !b.isUserAllowed(user.ID) {
		b.sendText(ectx, user.ID, update.EffectiveMessage.ID, i18n.T(lang, i18n.KeyPermissionDenied))
		return dispatcher.EndGroups
	}
	b.sendText(ectx, user.ID, update.EffectiveMessage.ID, i18n.T(lang, i18n.KeyHelp))
	return dispatcher.EndGroups
}

func (b *Bot) handleLang(ectx *ext.Context, update *ext.Update) error {
	if !isPrivateUserMessage(update) {
		return dispatcher.EndGroups
	}
	user := update.EffectiveUser()
	if user == nil {
		return dispatcher.EndGroups
	}
	lang := b.resolveUserLang(user.ID, user.LangCode)
	if !b.isUserAllowed(user.ID) {
		b.sendText(ectx, user.ID, update.EffectiveMessage.ID, i18n.T(lang, i18n.KeyPermissionDenied))
		return dispatcher.EndGroups
	}

	req := &tg.MessagesSendMessageRequest{
		Message:     i18n.T(lang, i18n.KeyLangPrompt, displayLangName(lang)),
		NoWebpage:   true,
		ReplyMarkup: buildLangKeyboard(),
		ReplyTo:     &tg.InputReplyToMessage{ReplyToMsgID: update.EffectiveMessage.ID},
	}
	if _, err := ectx.SendMessage(user.ID, req); err != nil {
		b.logger.Warn("send lang panel failed", "user_id", user.ID, "err", err)
	}
	return dispatcher.EndGroups
}

func (b *Bot) handleLangCallback(ectx *ext.Context, update *ext.Update) error {
	cbq := update.CallbackQuery
	if cbq == nil {
		return dispatcher.ContinueGroups
	}
	data := string(cbq.Data)
	if !strings.HasPrefix(data, langCallbackPrefix) {
		return dispatcher.ContinueGroups
	}

	userID := cbq.UserID
	curLang := b.userLangFromUpdate(update)
	if !b.isUserAllowed(userID) {
		_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
			QueryID: cbq.QueryID,
			Message: i18n.T(curLang, i18n.KeyPermissionDenied),
			Alert:   true,
		})
		return dispatcher.EndGroups
	}

	targetLang := strings.TrimPrefix(data, langCallbackPrefix)
	if !i18n.IsSupported(targetLang) {
		return dispatcher.EndGroups
	}

	if b.store != nil {
		if err := b.store.SetUserLang(userID, targetLang); err != nil {
			b.logger.Warn("save user lang failed", "user_id", userID, "lang", targetLang, "err", err)
			_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
				QueryID: cbq.QueryID,
				Message: i18n.T(curLang, i18n.KeyErrGeneric),
				Alert:   true,
			})
			return dispatcher.EndGroups
		}
	}

	confirmText := i18n.T(targetLang, i18n.KeyLangUpdated, displayLangName(targetLang))
	editReq := &tg.MessagesEditMessageRequest{
		ID:        cbq.MsgID,
		NoWebpage: true,
	}
	editReq.SetMessage(confirmText)
	editReq.SetReplyMarkup(buildLangKeyboard())
	if _, err := ectx.EditMessage(userID, editReq); err != nil && !isMessageNotModifiedError(err) {
		b.logger.Warn("edit lang message failed", "user_id", userID, "err", err)
	}

	_, _ = ectx.AnswerCallback(&tg.MessagesSetBotCallbackAnswerRequest{
		QueryID: cbq.QueryID,
		Message: confirmText,
	})
	return dispatcher.EndGroups
}

func displayLangName(lang string) string {
	if lang == i18n.LangZhTW {
		return i18n.T(i18n.LangZhTW, i18n.KeyLangNameTW)
	}
	return i18n.T(i18n.LangEN, i18n.KeyLangNameEN)
}

func buildLangKeyboard() *tg.ReplyInlineMarkup {
	return &tg.ReplyInlineMarkup{
		Rows: []tg.KeyboardButtonRow{
			{
				Buttons: []tg.KeyboardButtonClass{
					&tg.KeyboardButtonCallback{
						Text: i18n.T(i18n.LangEN, i18n.KeyLangNameEN),
						Data: []byte(langCallbackPrefix + i18n.LangEN),
					},
					&tg.KeyboardButtonCallback{
						Text: i18n.T(i18n.LangZhTW, i18n.KeyLangNameTW),
						Data: []byte(langCallbackPrefix + i18n.LangZhTW),
					},
				},
			},
		},
	}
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
