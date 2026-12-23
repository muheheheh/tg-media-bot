package i18n

var messagesZhTW = map[Key]string{
	KeyStart: `你好！我是專注於以下兩項功能的媒體轉傳與擷取機器人：

1. Telegram 訊息連結轉傳
傳送 Telegram 訊息連結，或直接轉傳圖片、影片、檔案與相簿，即可取得可再次轉傳的訊息。

2. 免登入社群媒體擷取（抖音／X／Instagram）
貼上抖音、X（Twitter）或 Instagram 貼文連結，即可免登入擷取原圖、影片、輪播相簿、原況照片與背景音樂。

範例：
• https://t.me/telegram/1
• https://www.douyin.com/video/7372484719365098803
• https://x.com/user/status/1234567890123456789
• https://www.instagram.com/p/CxYz1234567/

傳送 /help 查看支援格式與限制，或傳送 /lang 切換介面語言。`,

	KeyHelp: `支援格式與使用說明

1. Telegram 訊息連結轉傳
• 公開頻道／群組：https://t.me/<username>/<msg_id>
• 公開主題群組：https://t.me/<username>/<topic_id>/<msg_id>
• 私密頻道／群組：https://t.me/c/<channel_id>/<msg_id>
• 僅擷取相簿中的單一項目：在連結後方加上 ?single
• 可直接在私訊中轉傳或傳送圖片、影片、檔案或相簿（相簿會依原始順序合併傳送）
說明：在開放模式下，轉傳私密頻道連結前會先驗證你目前是否為該頻道成員。

2. 免登入社群媒體擷取
• 抖音：支援分享文案、v.douyin.com 短連結、douyin.com/video|note|slides、iesdouyin.com/share 與 modal_id 連結（無浮水印影片、圖文相簿、原況照片與「🎵 擷取音訊」）
• X（Twitter）：支援 x.com／twitter.com／fxtwitter.com／vxtwitter.com 推文連結（圖片、影片、GIF 與引用推文媒體）
• Instagram：支援 instagram.com/p|reel|reels|tv 與 instagr.am/p 連結（單圖、Reels 影片與多圖輪播）
• 不支援帳號主頁、合集、直播與限時動態連結

3. 限制與指令
• 僅限私訊使用
• 每位使用者同時限處理 1 項任務，並設有冷卻時間
• 單檔上限 500 MB，單次任務逾時時間為 5 分鐘
• 傳送 /lang 可切換顯示語言`,

	KeyFallbackGuide: `未偵測到 Telegram、抖音、X、Instagram 連結或媒體內容。

你可以傳送：
• Telegram 訊息連結（例如 https://t.me/telegram/1）
• 抖音、X（Twitter）或 Instagram 貼文連結
• 圖片、影片、檔案或相簿

傳送 /help 查看完整使用說明。`,

	KeyPermissionDenied: "你目前沒有使用此機器人的權限。",

	KeyProgressParsing:     "⏳ 正在解析 %s 連結...",
	KeyProgressDownloading: "⬇️ 正在下載媒體（%d/%d）...",
	KeyProgressUploading:   "⬆️ 正在上傳媒體（%d/%d）...",

	KeyCaptionAuthor:  "作者：%s",
	KeyCaptionSource:  "原始連結：%s",
	KeyCaptionPartial: "⚠️ 已傳送 %d/%d（失敗 %d）",
	KeyActionsLabel:   "操作：",

	KeyBtnExtractAudio: "🎵 擷取音訊",
	KeyBtnSource:       "🔗 原始連結",
	KeyAudioExtracting: "正在擷取音訊...",

	KeyErrUnsupportedLive:       "不支援直播連結，請傳送單一影片或圖文貼文連結。",
	KeyErrUnsupportedUser:       "不支援帳號主頁連結，請傳送單一影片或圖文貼文連結。",
	KeyErrUnsupportedCollection: "不支援合集連結，請傳送單一影片或圖文貼文連結。",
	KeyErrUnsupportedStory:      "不支援限時動態連結，請改傳公開貼文或 Reels 連結。",
	KeyErrUnsupportedLink:       "不支援此連結類型。",
	KeyErrCooldown:              "操作過於頻繁，請等候 %d 秒後再試。",
	KeyErrUserBusy:              "你目前已有進行中的任務，請等候完成後再試。",
	KeyErrServerBusy:            "目前處理佇列已滿，請稍後再試。",
	KeyErrPrivateAccessDenied:   "僅限目前為該私密頻道或群組成員的使用者轉傳此連結。",
	KeyErrMessageNotFound:       "找不到該則 Telegram 訊息，請確認連結或機器人權限。",
	KeyErrPostNotFound:          "找不到該篇貼文，可能已被刪除、設為不公開，或連結無效。",
	KeyErrEmptyMedia:            "此貼文沒有可下載的圖片或影片。",
	KeyErrParseFailed:           "連結解析失敗，請稍後再試。",
	KeyErrFileTooLarge:          "檔案超過 500 MB 單檔上限。",
	KeyErrTimeout:               "處理逾時，請稍後再試。",
	KeyErrCanceled:              "任務已取消。",
	KeyErrFloodWait:             "觸發 Telegram 頻率限制，請稍後再試。",
	KeyErrChannelAccess:         "機器人無法存取此頻道或群組，請確認是否為公開頻道或已正確授權。",
	KeyErrMessageDeleted:        "訊息不存在或已被刪除。",
	KeyErrPhotoDimensions:       "圖片尺寸超過 Telegram 限制。",
	KeyErrGeneric:               "處理失敗，請稍後再試。",

	KeyLangPrompt:  "目前語言：%s\n請選擇顯示語言：",
	KeyLangUpdated: "已將顯示語言切換為 %s。",
	KeyLangNameEN:  "English",
	KeyLangNameTW:  "繁體中文",

	KeyAdminStatus: `管理面板

• 存取模式：%s
• 白名單人數：%d
• 並行上限：%d
• 冷卻秒數：%d 秒
• 單檔上限：%d MB
• 目前活躍任務：%d
• 快取筆數：%d

白名單指令：/admin allow <user_id> | /admin deny <user_id>`,

	KeyAdminModeOpen:           "開放模式",
	KeyAdminModeWhitelist:      "白名單模式",
	KeyAdminBtnSwitchWhitelist: "🔒 切換為白名單",
	KeyAdminBtnSwitchOpen:      "🌐 切換為開放模式",
	KeyAdminBtnConcDec:         "並行數 -1",
	KeyAdminBtnConcInc:         "並行數 +1",
	KeyAdminBtnCoolDec:         "冷卻 -5s",
	KeyAdminBtnCoolInc:         "冷卻 +5s",
	KeyAdminBtnRefresh:         "🔄 重新整理",
	KeyAdminRefreshed:          "已重新整理",
	KeyAdminUpdated:            "已更新",
	KeyAdminAllowAdded:         "已將使用者 %d 加入白名單。",
	KeyAdminAllowExists:        "使用者 %d 已在白名單中。",
	KeyAdminDenyRemoved:        "已將使用者 %d 移出白名單。",
	KeyAdminDenyNotFound:       "使用者 %d 不在白名單中。",
	KeyAdminInvalidUsage:       "用法：/admin allow <user_id> 或 /admin deny <user_id>",
	KeyAdminNoPermission:       "需要管理員權限才能執行此操作。",
}
