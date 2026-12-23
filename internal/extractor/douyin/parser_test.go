package douyin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
)

func TestExtractURLAndClassification(t *testing.T) {
	cases := []struct {
		name        string
		input       string
		wantURL     string
		wantOK      bool
		wantUnsup   bool
		wantAwemeID string
	}{
		{
			name:    "share text with glued Chinese",
			input:   "7.69 Copy to open Douyin https://v.douyin.com/P_d0n7164Hc/\u590d\u5236\u6b64\u94fe\u63a5",
			wantURL: "https://v.douyin.com/P_d0n7164Hc/",
			wantOK:  true,
		},
		{
			name:        "direct video link",
			input:       "https://www.douyin.com/video/7372484719365098803",
			wantURL:     "https://www.douyin.com/video/7372484719365098803",
			wantOK:      true,
			wantAwemeID: "7372484719365098803",
		},
		{
			name:        "modal_id query",
			input:       "https://www.douyin.com/discover?modal_id=7372484719365098803",
			wantURL:     "https://www.douyin.com/discover?modal_id=7372484719365098803",
			wantOK:      true,
			wantAwemeID: "7372484719365098803",
		},
		{
			name:        "iesdouyin share note",
			input:       "https://www.iesdouyin.com/share/note/7372484719365098803/?region=CN",
			wantURL:     "https://www.iesdouyin.com/share/note/7372484719365098803/?region=CN",
			wantOK:      true,
			wantAwemeID: "7372484719365098803",
		},
		{
			name:      "user profile rejected",
			input:     "https://www.douyin.com/user/MS4wLjABAAAA123456",
			wantURL:   "https://www.douyin.com/user/MS4wLjABAAAA123456",
			wantOK:    true,
			wantUnsup: true,
		},
		{
			name:      "collection rejected",
			input:     "https://www.douyin.com/collection/71234567890",
			wantURL:   "https://www.douyin.com/collection/71234567890",
			wantOK:    true,
			wantUnsup: true,
		},
		{
			name:      "live rejected",
			input:     "https://live.douyin.com/123456789",
			wantURL:   "https://live.douyin.com/123456789",
			wantOK:    true,
			wantUnsup: true,
		},
		{
			name:   "unrelated url",
			input:  "https://example.com/video/123",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, ok := ExtractURL(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("ExtractURL ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if gotURL != tc.wantURL {
				t.Errorf("ExtractURL = %q, want %q", gotURL, tc.wantURL)
			}
			err := ClassifyUnsupported(gotURL)
			if tc.wantUnsup && !errors.Is(err, extractor.ErrUnsupportedLink) {
				t.Errorf("expected ErrUnsupportedLink, got %v", err)
			}
			if !tc.wantUnsup && err != nil {
				t.Errorf("unexpected unsupported error: %v", err)
			}
			if tc.wantAwemeID != "" {
				id, ok := ExtractAwemeID(gotURL)
				if !ok || id != tc.wantAwemeID {
					t.Errorf("ExtractAwemeID = (%q, %v), want (%q, true)", id, ok, tc.wantAwemeID)
				}
			}
		})
	}
}

func TestBuildPostLivePhotoAndBGMFallback(t *testing.T) {
	detail := &awemeDetail{
		AwemeID: "7999000111222",
		Desc:    "Live photo test",
		Author:  &awemeAuthor{Nickname: "TestAuthor"},
		Images: []awemeImage{
			{
				URLList: []string{"https://cdn.example.com/cover1.webp"},
				Width:   1080,
				Height:  1440,
				Video: &awemeVideo{
					PlayAddr: &awemeURLAddr{
						URLList: []string{"https://cdn.example.com/live1/playwm/clip.mp4"},
					},
					Width:    1080,
					Height:   1440,
					Duration: 850,
				},
			},
			{
				URLList: []string{"https://cdn.example.com/photo2.jpg"},
				Width:   1080,
				Height:  1440,
			},
		},
		Video: &awemeVideo{
			PlayAddr: &awemeURLAddr{
				URI: "https://sf3-cdn-tos.douyinstatic.com/obj/ies-music/7123456.mp3",
			},
		},
		Music: &awemeMusic{
			Title:  "Background Music",
			Author: "Musician",
			// PlayURL intentionally empty to verify BGM fallback from video.play_addr.uri
		},
	}

	headers := map[string]string{
		"User-Agent": defaultMobileUA,
		"Referer":    defaultReferer,
	}
	post := buildPostFromDetail(detail.AwemeID, detail, headers)
	if post.Platform != PlatformName || post.PostID != "7999000111222" {
		t.Fatalf("unexpected post identity: %+v", post)
	}
	if len(post.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(post.Items))
	}
	if post.Items[0].Type != extractor.MediaTypeVideo || !post.Items[0].IsLive {
		t.Errorf("item[0] should be live video, got %+v", post.Items[0])
	}
	if !strings.Contains(post.Items[0].URLs[0], "/play/") {
		t.Errorf("expected playwm replaced with play, got %q", post.Items[0].URLs[0])
	}
	if post.Items[0].Headers["Referer"] != defaultReferer {
		t.Errorf("expected Referer header on item[0], got %+v", post.Items[0].Headers)
	}
	if post.Items[1].Type != extractor.MediaTypeImage {
		t.Errorf("item[1] should be image, got %+v", post.Items[1])
	}
	if post.Audio == nil || len(post.Audio.URLs) != 1 {
		t.Fatalf("expected BGM fallback audio, got %+v", post.Audio)
	}
	if post.Audio.Title != "Background Music" {
		t.Errorf("Audio.Title = %q, want Background Music", post.Audio.Title)
	}
	if post.Audio.Headers["Referer"] != defaultReferer {
		t.Errorf("expected Referer header on audio, got %+v", post.Audio.Headers)
	}
}

func TestParseRouterDataHTMLFallback(t *testing.T) {
	html := `<!doctype html><html><head><script>window._ROUTER_DATA = {"loaderData":{"video_(id)/page":{"videoInfoRes":{"item_list":[{"aweme_id":"123456","desc":"Fallback test","author":{"nickname":"FallbackAuthor"},"video":{"width":720,"height":1280,"duration":15200,"play_addr":{"url_list":["https://aweme.snssdk.com/aweme/v1/playwm/?video_id=abc"]}}}]}}}};</script></head></html>`

	post, err := ParseRouterDataHTML("123456", html)
	if err != nil {
		t.Fatalf("ParseRouterDataHTML failed: %v", err)
	}
	if post.Author != "FallbackAuthor" || post.Desc != "Fallback test" {
		t.Errorf("unexpected metadata: %+v", post)
	}
	if len(post.Items) != 1 || post.Items[0].Type != extractor.MediaTypeVideo {
		t.Fatalf("unexpected items: %+v", post.Items)
	}
	if !strings.Contains(post.Items[0].URLs[0], "/play/") {
		t.Errorf("watermark not removed: %q", post.Items[0].URLs[0])
	}
}

func TestParserDualChannelFallbackHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/amemv") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<script>window._ROUTER_DATA = {"loaderData":{"video_(id)/page":{"videoInfoRes":{"item_list":[{"aweme_id":"999","desc":"fallback ok","author":{"nickname":"u"},"video":{"play_addr":{"url_list":["https://cdn.example.com/playwm/v.mp4"]}}}]}}}}</script>`))
	}))
	defer srv.Close()

	p := NewParser(srv.Client())
	p.amemvBase = srv.URL + "/amemv?aweme_id=%s"
	p.iesBase = srv.URL + "/share/%s/%s/"

	post, err := p.Extract(context.Background(), "999")
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if post.Desc != "fallback ok" || len(post.Items) != 1 {
		t.Errorf("unexpected post: %+v", post)
	}
}

func TestLiveDouyinLinksViaRegistry(t *testing.T) {
	if os.Getenv("DOUYIN_LIVE_TEST") != "1" {
		t.Skip("set DOUYIN_LIVE_TEST=1 to run live Douyin parsing checks")
	}

	reg := extractor.NewRegistry(NewParser(nil))
	cases := []struct {
		name string
		url  string
	}{
		{name: "live_photo", url: "https://v.douyin.com/P_d0n7164Hc/"},
		{name: "regular_video", url: "https://www.douyin.com/video/7372484719365098803"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			post, err := reg.Extract(ctx, tc.url)
			if err != nil {
				t.Fatalf("Registry.Extract(%s) failed: %v", tc.url, err)
			}
			if post.Platform != PlatformName || len(post.Items) == 0 {
				t.Fatalf("Registry.Extract(%s) returned invalid post: %+v", tc.url, post)
			}
			liveCount, imgCount, vidCount := 0, 0, 0
			for _, it := range post.Items {
				switch {
				case it.Type == extractor.MediaTypeImage:
					imgCount++
				case it.IsLive:
					liveCount++
				default:
					vidCount++
				}
			}
			hasAudio := post.Audio != nil && len(post.Audio.URLs) > 0
			t.Logf("platform=%s post_id=%s author=%q items=%d (video=%d live=%d image=%d) audio=%v",
				post.Platform, post.PostID, post.Author, len(post.Items), vidCount, liveCount, imgCount, hasAudio)
		})
	}
}
