package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
)

func TestMetadataAndURLMatch(t *testing.T) {
	ext := New(nil)
	if ext.Name() != "instagram" {
		t.Fatalf("Name() = %q, want instagram", ext.Name())
	}
	if ext.DisplayName() != "Instagram" {
		t.Fatalf("DisplayName() = %q, want Instagram", ext.DisplayName())
	}

	cases := []struct {
		name     string
		input    string
		wantOK   bool
		wantCode string
		wantErr  error
		wantKind string
	}{
		{
			name:     "standard post",
			input:    "https://www.instagram.com/p/CxYz1234567/?igsh=abc",
			wantOK:   true,
			wantCode: "CxYz1234567",
		},
		{
			name:     "reel url",
			input:    "https://www.instagram.com/reel/AbCdEfGh123/",
			wantOK:   true,
			wantCode: "AbCdEfGh123",
		},
		{
			name:     "reels plural url",
			input:    "https://www.instagram.com/reels/ReEl9876543/",
			wantOK:   true,
			wantCode: "ReEl9876543",
		},
		{
			name:     "tv url",
			input:    "https://www.instagram.com/tv/TvCoDe12345/",
			wantOK:   true,
			wantCode: "TvCoDe12345",
		},
		{
			name:     "short instagr.am url",
			input:    "Look at https://instagr.am/p/ShortCode99/",
			wantOK:   true,
			wantCode: "ShortCode99",
		},
		{
			name:     "username prefixed post",
			input:    "https://www.instagram.com/natgeo/p/UserPrefixed1/",
			wantOK:   true,
			wantCode: "UserPrefixed1",
		},
		{
			name:     "story unsupported",
			input:    "https://www.instagram.com/stories/natgeo/3123456789012345678/",
			wantOK:   true,
			wantErr:  extractor.ErrUnsupportedLink,
			wantKind: "story",
		},
		{
			name:     "profile unsupported",
			input:    "https://www.instagram.com/natgeo/",
			wantOK:   true,
			wantErr:  extractor.ErrUnsupportedLink,
			wantKind: "profile",
		},
		{
			name:    "reserved explore path",
			input:   "https://www.instagram.com/explore/",
			wantOK:  true,
			wantErr: extractor.ErrUnsupportedLink,
		},
		{
			name:   "unrelated url",
			input:  "https://example.com/p/CxYz1234567/",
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
				if tc.wantKind != "" {
					var unsup *extractor.UnsupportedLinkError
					if !errors.As(err, &unsup) || unsup.Platform != "instagram" || unsup.Kind != tc.wantKind {
						t.Fatalf("expected UnsupportedLinkError(instagram, %s), got %#v", tc.wantKind, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve(%q) unexpected err: %v", tc.input, err)
			}
			if ref.Platform != "instagram" || ref.PostID != tc.wantCode {
				t.Fatalf("Resolve(%q) = %+v, want PostID %q", tc.input, ref, tc.wantCode)
			}
		})
	}
}

func TestExtractGraphQLSingleReelCarouselAndSessionCache(t *testing.T) {
	var homeHits atomic.Int32
	var gqlHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			homeHits.Add(1)
			http.SetCookie(w, &http.Cookie{
				Name:  "csrftoken",
				Value: "anon-csrf-123",
				Path:  "/",
			})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html>ok</html>"))
			return

		case "/graphql/query":
			gqlHits.Add(1)
			if r.Header.Get("X-IG-App-ID") != defaultIGAppID {
				t.Errorf("missing/unexpected X-IG-App-ID: %q", r.Header.Get("X-IG-App-ID"))
			}
			if r.Header.Get("X-CSRFToken") != "anon-csrf-123" {
				t.Errorf("missing/unexpected X-CSRFToken: %q", r.Header.Get("X-CSRFToken"))
			}
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			var vars struct {
				Shortcode string `json:"shortcode"`
			}
			_ = json.Unmarshal([]byte(r.FormValue("variables")), &vars)
			docID := r.FormValue("doc_id")

			w.Header().Set("Content-Type", "application/json")
			switch vars.Shortcode {
			case "SingleImg1":
				_, _ = w.Write([]byte(`{
					"data": {
						"xdt_shortcode_media": {
							"shortcode": "SingleImg1",
							"is_video": false,
							"display_url": "https://cdn.example.com/single.jpg",
							"dimensions": {"width": 1080, "height": 1350},
							"owner": {"username": "photog", "full_name": "Photo Grapher"},
							"edge_media_to_caption": {"edges": [{"node": {"text": "Sunset view"}}]}
						}
					}
				}`))
			case "ReelClip1":
				_, _ = w.Write([]byte(`{
					"data": {
						"xdt_shortcode_media": {
							"shortcode": "ReelClip1",
							"product_type": "clips",
							"is_video": true,
							"video_url": "https://cdn.example.com/reel.mp4",
							"display_url": "https://cdn.example.com/reel_cover.jpg",
							"video_duration": 18.25,
							"dimensions": {"width": 720, "height": 1280},
							"owner": {"username": "reeler"},
							"edge_media_to_caption": {"edges": [{"node": {"text": "Quick clip"}}]}
						}
					}
				}`))
			case "Carousel1":
				// Force fallback to the second doc_id.
				if docID == defaultDocIDs[0] {
					_, _ = w.Write([]byte(`{"data": {"xdt_shortcode_media": null}}`))
					return
				}
				_, _ = w.Write([]byte(`{
					"data": {
						"shortcode_media": {
							"shortcode": "Carousel1",
							"owner": {"username": "gallery"},
							"edge_media_to_caption": {"edges": [{"node": {"text": "Mixed carousel"}}]},
							"edge_sidecar_to_children": {
								"edges": [
									{
										"node": {
											"is_video": false,
											"display_url": "https://cdn.example.com/c1.jpg",
											"dimensions": {"width": 1080, "height": 1080}
										}
									},
									{
										"node": {
											"is_video": true,
											"video_url": "https://cdn.example.com/c2.mp4",
											"display_url": "https://cdn.example.com/c2_cover.jpg",
											"video_duration": 7.5,
											"dimensions": {"width": 1080, "height": 1920}
										}
									}
								]
							}
						}
					}
				}`))
			default:
				_, _ = w.Write([]byte(`{"data": {"xdt_shortcode_media": null}}`))
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	ext := New(srv.Client())
	ext.baseURL = srv.URL
	ext.csrfTTL = time.Hour

	// 1. Single image
	p1, err := ext.Extract(context.Background(), "SingleImg1")
	if err != nil {
		t.Fatalf("Extract(SingleImg1) failed: %v", err)
	}
	if p1.CanonicalURL != "https://www.instagram.com/p/SingleImg1/" {
		t.Errorf("CanonicalURL = %q", p1.CanonicalURL)
	}
	if p1.Author != "Photo Grapher (@photog)" || p1.Desc != "Sunset view" {
		t.Errorf("unexpected metadata: %+v", p1)
	}
	if len(p1.Items) != 1 || p1.Items[0].Type != extractor.MediaTypeImage || p1.Items[0].Width != 1080 {
		t.Errorf("unexpected single image item: %+v", p1.Items)
	}
	if p1.Headers["Referer"] != defaultReferer || p1.Headers["User-Agent"] == "" {
		t.Errorf("missing download headers: %+v", p1.Headers)
	}

	// 2. Reel video
	p2, err := ext.Extract(context.Background(), "ReelClip1")
	if err != nil {
		t.Fatalf("Extract(ReelClip1) failed: %v", err)
	}
	if p2.CanonicalURL != "https://www.instagram.com/reel/ReelClip1/" {
		t.Errorf("Reel CanonicalURL = %q, want /reel/ReelClip1/", p2.CanonicalURL)
	}
	if len(p2.Items) != 1 || p2.Items[0].Type != extractor.MediaTypeVideo || p2.Items[0].DurationMs != 18250 || p2.Items[0].CoverURLs[0] != "https://cdn.example.com/reel_cover.jpg" {
		t.Errorf("unexpected reel item: %+v", p2.Items)
	}

	// 3. Carousel via second doc_id
	p3, err := ext.Extract(context.Background(), "Carousel1")
	if err != nil {
		t.Fatalf("Extract(Carousel1) failed: %v", err)
	}
	if len(p3.Items) != 2 || p3.Items[0].Type != extractor.MediaTypeImage || p3.Items[1].Type != extractor.MediaTypeVideo || p3.Items[1].DurationMs != 7500 {
		t.Errorf("unexpected carousel items: %+v", p3.Items)
	}

	// Verify homepage CSRF bootstrap happened only once across all 3 extracts.
	if homeHits.Load() != 1 {
		t.Errorf("homeHits = %d, want 1 (CSRF session should be cached)", homeHits.Load())
	}
	if gqlHits.Load() != 4 {
		t.Errorf("gqlHits = %d, want 4 (1 + 1 + 2 doc_ids)", gqlHits.Load())
	}
}

func TestExtractEmbedFallbackWhenGraphQLRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			http.SetCookie(w, &http.Cookie{Name: "csrftoken", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/graphql/query":
			http.Error(w, "rate limited", http.StatusTooManyRequests)
		case r.URL.Path == "/p/EmbedJSON1/embed/captioned/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><script>
				window.__additionalDataLoaded('extra', {"shortcode_media": {
					"shortcode": "EmbedJSON1",
					"is_video": false,
					"display_url": "https://cdn.example.com/embed_json.jpg",
					"dimensions": {"width": 900, "height": 900},
					"owner": {"username": "embed_author"},
					"edge_media_to_caption": {"edges": [{"node": {"text": "From embed JSON"}}]}
				}});
			</script></html>`))
		case r.URL.Path == "/p/EmbedEscaped1/embed/captioned/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><script>
				var s = "{\"gql_data\":{\"shortcode_media\":{\"shortcode\":\"EmbedEscaped1\",\"is_video\":true,\"video_url\":\"https:\/\/cdn.example.com\/esc.mp4\",\"display_url\":\"https:\/\/cdn.example.com\/esc.jpg\",\"video_duration\":5.0}}}";
			</script></html>`))
		case r.URL.Path == "/p/EmbedHTML1/embed/captioned/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html>
				<head><meta property="og:description" content="Plain embed caption"></head>
				<body>
					<span class="UsernameText">plain_user</span>
					<img class="EmbeddedMediaImage" src="https://cdn.example.com/plain.jpg?a=1&amp;b=2" />
				</body>
			</html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ext := New(srv.Client())
	ext.baseURL = srv.URL

	// 1. window.__additionalDataLoaded JSON fallback.
	p1, err := ext.Extract(context.Background(), "EmbedJSON1")
	if err != nil {
		t.Fatalf("Extract(EmbedJSON1) failed: %v", err)
	}
	if len(p1.Items) != 1 || p1.Items[0].URLs[0] != "https://cdn.example.com/embed_json.jpg" || p1.Author != "@embed_author" {
		t.Errorf("unexpected EmbedJSON1 post: %+v", p1)
	}

	// 2. Escaped gql_data JSON fallback + reel hint preservation via Resolve.
	if _, err := ext.Resolve(context.Background(), "https://www.instagram.com/reel/EmbedEscaped1/"); err != nil {
		t.Fatalf("Resolve(EmbedEscaped1) failed: %v", err)
	}
	p2, err := ext.Extract(context.Background(), "EmbedEscaped1")
	if err != nil {
		t.Fatalf("Extract(EmbedEscaped1) failed: %v", err)
	}
	if p2.CanonicalURL != "https://www.instagram.com/reel/EmbedEscaped1/" {
		t.Errorf("CanonicalURL = %q, want /reel/EmbedEscaped1/", p2.CanonicalURL)
	}
	if len(p2.Items) != 1 || p2.Items[0].Type != extractor.MediaTypeVideo || p2.Items[0].URLs[0] != "https://cdn.example.com/esc.mp4" {
		t.Errorf("unexpected EmbedEscaped1 post: %+v", p2)
	}

	// 3. Plain EmbeddedMediaImage HTML fallback.
	p3, err := ext.Extract(context.Background(), "EmbedHTML1")
	if err != nil {
		t.Fatalf("Extract(EmbedHTML1) failed: %v", err)
	}
	if len(p3.Items) != 1 || p3.Items[0].URLs[0] != "https://cdn.example.com/plain.jpg?a=1&b=2" {
		t.Errorf("unexpected EmbedHTML1 items: %+v", p3.Items)
	}
	if p3.Author != "@plain_user" || !strings.Contains(p3.Desc, "Plain embed caption") {
		t.Errorf("unexpected EmbedHTML1 metadata: author=%q desc=%q", p3.Author, p3.Desc)
	}

	// 4. Not found on embed fallback.
	if _, err := ext.Extract(context.Background(), "DoesNotExist1"); !errors.Is(err, extractor.ErrNotFound) {
		t.Errorf("Extract(DoesNotExist1) err = %v, want ErrNotFound", err)
	}
}
