package extractor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type stubExtractor struct {
	name        string
	displayName string
	prefix      string
	postID      string
	post        *Post
	resolveErr  error
	extractErr  error
}

func (s *stubExtractor) Name() string        { return s.name }
func (s *stubExtractor) DisplayName() string { return s.displayName }
func (s *stubExtractor) Match(text string) (string, bool) {
	if strings.Contains(text, s.prefix) {
		return text, true
	}
	return "", false
}
func (s *stubExtractor) Resolve(_ context.Context, input string) (Ref, error) {
	if s.resolveErr != nil {
		return Ref{}, s.resolveErr
	}
	return Ref{Platform: s.name, PostID: s.postID, RawURL: input}, nil
}
func (s *stubExtractor) Extract(_ context.Context, postID string) (*Post, error) {
	if s.extractErr != nil {
		return nil, s.extractErr
	}
	if s.post != nil {
		return s.post, nil
	}
	return &Post{Platform: s.name, PostID: postID}, nil
}

func TestRegistryOrderAndLookup(t *testing.T) {
	ext1 := &stubExtractor{name: "alpha", displayName: "Alpha", prefix: "alpha.example", postID: "101"}
	ext2 := &stubExtractor{name: "beta", displayName: "Beta", prefix: "beta.example", postID: "202"}

	reg := NewRegistry(ext1, ext2)

	if len(reg.List()) != 2 {
		t.Fatalf("len(List) = %d, want 2", len(reg.List()))
	}
	if got, ok := reg.Get("BETA"); !ok || got.Name() != "beta" {
		t.Fatalf("Get(BETA) = (%v, %v), want beta", got, ok)
	}

	matched, raw, ok := reg.Match("check https://beta.example/p/202")
	if !ok || matched.Name() != "beta" || raw == "" {
		t.Fatalf("Match failed: ext=%v raw=%q ok=%v", matched, raw, ok)
	}

	post, err := reg.Extract(context.Background(), "https://alpha.example/p/101")
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if post.Platform != "alpha" || post.PostID != "101" {
		t.Errorf("unexpected post: %+v", post)
	}

	post2, err := reg.ExtractByID(context.Background(), "beta", "202")
	if err != nil {
		t.Fatalf("ExtractByID failed: %v", err)
	}
	if post2.Platform != "beta" || post2.PostID != "202" {
		t.Errorf("unexpected post2: %+v", post2)
	}

	if _, err := reg.Extract(context.Background(), "https://unknown.example/1"); !errors.Is(err, ErrUnsupportedLink) {
		t.Errorf("expected ErrUnsupportedLink for unknown url, got %v", err)
	}
	if _, err := reg.ExtractByID(context.Background(), "gamma", "1"); !errors.Is(err, ErrUnsupportedLink) {
		t.Errorf("expected ErrUnsupportedLink for unknown platform, got %v", err)
	}
}

func TestRefCacheKeyAndHeadersMerge(t *testing.T) {
	ref := Ref{Platform: "douyin", PostID: "7721738805773942180"}
	if got := ref.CacheKey(); got != "douyin:7721738805773942180" {
		t.Fatalf("CacheKey = %q, want douyin:7721738805773942180", got)
	}

	post := &Post{
		Platform: "douyin",
		PostID:   "123",
		Headers: map[string]string{
			"User-Agent": "BaseUA",
			"Referer":    "https://www.douyin.com/",
		},
		Audio: &AudioInfo{
			Headers: map[string]string{
				"User-Agent": "AudioUA",
			},
		},
	}

	itemH := post.ItemHeaders(MediaItem{Headers: map[string]string{"X-Test": "1"}})
	if itemH["User-Agent"] != "BaseUA" || itemH["Referer"] != "https://www.douyin.com/" || itemH["X-Test"] != "1" {
		t.Errorf("unexpected ItemHeaders: %+v", itemH)
	}

	audioH := post.AudioHeaders()
	if audioH["User-Agent"] != "AudioUA" || audioH["Referer"] != "https://www.douyin.com/" {
		t.Errorf("unexpected AudioHeaders: %+v", audioH)
	}
}
