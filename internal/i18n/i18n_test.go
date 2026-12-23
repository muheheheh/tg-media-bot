package i18n

import (
	"strings"
	"testing"
)

func TestResolveLangPriority(t *testing.T) {
	cases := []struct {
		name       string
		stored     string
		tgLangCode string
		want       string
	}{
		{
			name:       "stored en overrides zh telegram lang",
			stored:     LangEN,
			tgLangCode: "zh-hant",
			want:       LangEN,
		},
		{
			name:       "stored zh-TW overrides en telegram lang",
			stored:     LangZhTW,
			tgLangCode: "en",
			want:       LangZhTW,
		},
		{
			name:       "unset stored follows zh-hans telegram lang to zh-TW",
			stored:     "",
			tgLangCode: "zh-hans",
			want:       LangZhTW,
		},
		{
			name:       "unset stored follows zh-TW telegram lang",
			stored:     "",
			tgLangCode: "zh-TW",
			want:       LangZhTW,
		},
		{
			name:       "unset stored follows plain zh",
			stored:     "",
			tgLangCode: "zh",
			want:       LangZhTW,
		},
		{
			name:       "unset stored defaults non-zh to en",
			stored:     "",
			tgLangCode: "ja",
			want:       LangEN,
		},
		{
			name:       "unset stored with empty tg lang defaults to en",
			stored:     "",
			tgLangCode: "",
			want:       LangEN,
		},
		{
			name:       "invalid stored falls back to tg lang",
			stored:     "fr",
			tgLangCode: "zh-hk",
			want:       LangZhTW,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveLang(tc.stored, tc.tgLangCode); got != tc.want {
				t.Errorf("ResolveLang(%q, %q) = %q, want %q", tc.stored, tc.tgLangCode, got, tc.want)
			}
		})
	}
}

func TestAllKeysHaveNonEmptyTranslations(t *testing.T) {
	keys := AllKeys()
	if len(keys) == 0 {
		t.Fatal("AllKeys returned empty slice")
	}

	for _, lang := range []string{LangEN, LangZhTW} {
		cat, ok := catalogs[lang]
		if !ok {
			t.Fatalf("missing catalog for %q", lang)
		}
		for _, k := range keys {
			v, exists := cat[k]
			if !exists {
				t.Errorf("catalog %q missing key %q", lang, k)
				continue
			}
			if strings.TrimSpace(v) == "" {
				t.Errorf("catalog %q has empty translation for key %q", lang, k)
			}
		}
	}
}

func TestTranslationFormatting(t *testing.T) {
	if got := T(LangEN, KeyProgressDownloading, 2, 5); got != "⬇️ Downloading media (2/5)..." {
		t.Errorf("unexpected EN progress: %q", got)
	}
	if got := T(LangZhTW, KeyProgressDownloading, 2, 5); got != "⬇️ 正在下載媒體（2/5）..." {
		t.Errorf("unexpected zh-TW progress: %q", got)
	}
	if got := T("unknown", KeyBtnExtractAudio); got != "🎵 Extract Audio" {
		t.Errorf("unknown lang should fallback to EN, got %q", got)
	}
}
