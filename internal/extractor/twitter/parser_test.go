package twitter

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
)

func TestMetadataAndURLMatch(t *testing.T) {
	ext := New(nil)
	if ext.Name() != "twitter" {
		t.Fatalf("Name() = %q, want twitter", ext.Name())
	}
	if ext.DisplayName() != "X" {
		t.Fatalf("DisplayName() = %q, want X", ext.DisplayName())
	}

	cases := []struct {
		name    string
		input   string
		wantOK  bool
		wantID  string
		wantErr error
		wantKnd string
	}{
		{
			name:   "x.com status",
			input:  "check this out https://x.com/avuserv/status/2134502176584007939?s=20",
			wantOK: true,
			wantID: "2134502176584007939",
		},
		{
			name:   "twitter.com status",
			input:  "https://twitter.com/jack/status/20",
			wantOK: true,
			wantID: "20",
		},
		{
			name:   "mobile.twitter.com status",
			input:  "https://mobile.twitter.com/nasa/status/1234567890123456789",
			wantOK: true,
			wantID: "1234567890123456789",
		},
		{
			name:   "mobile.x.com status",
			input:  "https://mobile.x.com/nasa/status/1234567890123456789/photo/1",
			wantOK: true,
			wantID: "1234567890123456789",
		},
		{
			name:   "fxtwitter status",
			input:  "https://fxtwitter.com/user1/status/999888777",
			wantOK: true,
			wantID: "999888777",
		},
		{
			name:   "vxtwitter status",
			input:  "https://vxtwitter.com/user2/status/666555444.",
			wantOK: true,
			wantID: "666555444",
		},
		{
			name:   "i web status",
			input:  "https://x.com/i/web/status/111222333444",
			wantOK: true,
			wantID: "111222333444",
		},
		{
			name:   "i status",
			input:  "https://x.com/i/status/555666777888",
			wantOK: true,
			wantID: "555666777888",
		},
		{
			name:    "profile link",
			input:   "https://x.com/elonmusk",
			wantOK:  true,
			wantErr: extractor.ErrUnsupportedLink,
			wantKnd: "profile",
		},
		{
			name:    "profile media tab",
			input:   "https://twitter.com/nasa/media",
			wantOK:  true,
			wantErr: extractor.ErrUnsupportedLink,
			wantKnd: "profile",
		},
		{
			name:    "reserved home path",
			input:   "https://x.com/home",
			wantOK:  true,
			wantErr: extractor.ErrUnsupportedLink,
		},
		{
			name:   "non twitter url ignored",
			input:  "https://example.com/user/status/12345",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, matched := ext.Match(tc.input)
			if matched != tc.wantOK {
				t.Fatalf("Match(%q) = %v, want %v", tc.input, matched, tc.wantOK)
			}
			if !matched {
				return
			}
			ref, err := ext.Resolve(context.Background(), tc.input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Resolve(%q) err = %v, want %v", tc.input, err, tc.wantErr)
				}
				if tc.wantKnd != "" {
					var unsup *extractor.UnsupportedLinkError
					if !errors.As(err, &unsup) || unsup.Platform != "twitter" || unsup.Kind != tc.wantKnd {
						t.Fatalf("expected UnsupportedLinkError(twitter, %s), got %#v", tc.wantKnd, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve(%q) unexpected err: %v", tc.input, err)
			}
			if ref.Platform != "twitter" || ref.PostID != tc.wantID {
				t.Fatalf("Resolve(%q) = %+v, want PostID %q", tc.input, ref, tc.wantID)
			}
		})
	}
}

func TestExtractVxTwitterPrimaryMediaVariants(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Twitter/status/1001":
			_, _ = w.Write([]byte(`{
				"tweetID": "1001",
				"text": "Photo and video tweet",
				"user_name": "Alice",
				"user_screen_name": "alice_dev",
				"media_extended": [
					{
						"type": "image",
						"url": "https://pbs.twimg.com/media/photo1.jpg",
						"size": {"width": 1200, "height": 800}
					},
					{
						"type": "video",
						"url": "https://video.twimg.com/ext_tw_video/1001/vid.mp4",
						"thumbnail_url": "https://pbs.twimg.com/ext_tw_video_thumb/1001.jpg",
						"duration_millis": 12500,
						"size": {"width": 1280, "height": 720}
					},
					{
						"type": "gif",
						"url": "https://video.twimg.com/tweet_video/1001.mp4",
						"thumbnail_url": "https://pbs.twimg.com/tweet_video_thumb/1001.jpg",
						"duration_millis": 3000,
						"size": {"width": 480, "height": 480}
					}
				]
			}`))
		case "/Twitter/status/1002":
			_, _ = w.Write([]byte(`{
				"tweetID": "1002",
				"text": "Quoting media tweet",
				"user_name": "Bob",
				"user_screen_name": "",
				"media_extended": [],
				"qrt": {
					"tweetID": "999",
					"media_extended": [
						{
							"type": "image",
							"url": "https://pbs.twimg.com/media/quoted.jpg",
							"size": {"width": 800, "height": 600}
						}
					]
				}
			}`))
		case "/Twitter/status/1003":
			_, _ = w.Write([]byte(`{
				"tweetID": "1003",
				"text": "Legacy mediaURLs only",
				"user_screen_name": "carol",
				"mediaURLs": [
					"https://pbs.twimg.com/media/a.jpg",
					"https://video.twimg.com/ext_tw_video/b.mp4"
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ext := New(srv.Client())
	ext.vxBase = srv.URL
	ext.fxBase = srv.URL

	// Multi-media tweet (image + video + gif).
	post, err := ext.Extract(context.Background(), "1001")
	if err != nil {
		t.Fatalf("Extract(1001) failed: %v", err)
	}
	if post.CanonicalURL != "https://x.com/alice_dev/status/1001" {
		t.Errorf("CanonicalURL = %q", post.CanonicalURL)
	}
	if post.Author != "Alice (@alice_dev)" || post.Desc != "Photo and video tweet" {
		t.Errorf("unexpected metadata: author=%q desc=%q", post.Author, post.Desc)
	}
	if len(post.Items) != 3 {
		t.Fatalf("len(Items) = %d, want 3", len(post.Items))
	}
	if post.Items[0].Type != extractor.MediaTypeImage || post.Items[0].Width != 1200 {
		t.Errorf("item[0] = %+v", post.Items[0])
	}
	if post.Items[1].Type != extractor.MediaTypeVideo || post.Items[1].DurationMs != 12500 || len(post.Items[1].CoverURLs) != 1 {
		t.Errorf("item[1] = %+v", post.Items[1])
	}
	if post.Items[2].Type != extractor.MediaTypeVideo || post.Items[2].DurationMs != 3000 {
		t.Errorf("item[2] = %+v", post.Items[2])
	}

	// Quoted tweet fallback & empty screen_name canonical URL.
	qPost, err := ext.Extract(context.Background(), "1002")
	if err != nil {
		t.Fatalf("Extract(1002) failed: %v", err)
	}
	if qPost.CanonicalURL != "https://x.com/i/status/1002" {
		t.Errorf("CanonicalURL = %q, want https://x.com/i/status/1002", qPost.CanonicalURL)
	}
	if len(qPost.Items) != 1 || qPost.Items[0].URLs[0] != "https://pbs.twimg.com/media/quoted.jpg" {
		t.Errorf("unexpected qrt items: %+v", qPost.Items)
	}

	// mediaURLs fallback.
	legacyPost, err := ext.Extract(context.Background(), "1003")
	if err != nil {
		t.Fatalf("Extract(1003) failed: %v", err)
	}
	if len(legacyPost.Items) != 2 || legacyPost.Items[0].Type != extractor.MediaTypeImage || legacyPost.Items[1].Type != extractor.MediaTypeVideo {
		t.Errorf("unexpected mediaURLs items: %+v", legacyPost.Items)
	}
}

func TestExtractFallbackToFxTwitterAndErrors(t *testing.T) {
	var vxHits, fxHits atomic.Int32

	vxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vxHits.Add(1)
		switch r.URL.Path {
		case "/Twitter/status/2001":
			http.Error(w, "upstream error", http.StatusBadGateway)
		case "/Twitter/status/2002":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tweetID":"2002","text":"text only","user_screen_name":"textonly"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer vxSrv.Close()

	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fxHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/i/status/2001":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"message": "OK",
				"tweet": {
					"id": "2001",
					"text": "Recovered from fxtwitter",
					"author": {"name": "FX User", "screen_name": "fxuser"},
					"media": {
						"all": [
							{"type": "photo", "url": "https://pbs.twimg.com/media/fx1.jpg", "width": 1000, "height": 500},
							{"type": "video", "url": "https://video.twimg.com/fx2.mp4", "thumbnail_url": "https://pbs.twimg.com/fx2.jpg", "width": 1920, "height": 1080, "duration": 9.5}
						]
					}
				}
			}`))
		case "/i/status/2002":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"message": "OK",
				"tweet": {
					"id": "2002",
					"text": "text only",
					"author": {"name": "Text Only", "screen_name": "textonly"}
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":404,"message":"NOT_FOUND"}`))
		}
	}))
	defer fxSrv.Close()

	ext := New(vxSrv.Client())
	ext.vxBase = vxSrv.URL
	ext.fxBase = fxSrv.URL

	// Primary 502 -> automatic fallback to fxtwitter.
	post, err := ext.Extract(context.Background(), "2001")
	if err != nil {
		t.Fatalf("Extract(2001) fallback failed: %v", err)
	}
	if vxHits.Load() != 1 || fxHits.Load() != 1 {
		t.Errorf("expected 1 vx hit and 1 fx hit, got vx=%d fx=%d", vxHits.Load(), fxHits.Load())
	}
	if post.CanonicalURL != "https://x.com/fxuser/status/2001" || post.Author != "FX User (@fxuser)" {
		t.Errorf("unexpected fallback post metadata: %+v", post)
	}
	if len(post.Items) != 2 || post.Items[1].DurationMs != 9500 || post.Items[1].CoverURLs[0] != "https://pbs.twimg.com/fx2.jpg" {
		t.Errorf("unexpected fallback items: %+v", post.Items)
	}

	// Text-only tweet -> ErrEmptyMedia.
	if _, err := ext.Extract(context.Background(), "2002"); !errors.Is(err, extractor.ErrEmptyMedia) {
		t.Errorf("Extract(2002) err = %v, want ErrEmptyMedia", err)
	}

	// Missing tweet -> ErrNotFound.
	if _, err := ext.Extract(context.Background(), "999999"); !errors.Is(err, extractor.ErrNotFound) {
		t.Errorf("Extract(999999) err = %v, want ErrNotFound", err)
	}
}
