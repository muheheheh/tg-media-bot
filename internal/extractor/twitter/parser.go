package twitter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
)

const (
	// PlatformName is the unique identifier for the X (Twitter) extractor.
	PlatformName = "twitter"
	// PlatformDisplayName is the human-readable platform label.
	PlatformDisplayName = "X"

	defaultAPIUserAgent   = "tg-media-bot/1.0 (+https://github.com/muheheheh/tg-media-bot)"
	defaultMediaUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	defaultReferer        = "https://x.com/"
	defaultVxBase         = "https://api.vxtwitter.com"
	defaultFxBase         = "https://api.fxtwitter.com"
)

var _ extractor.Extractor = (*Extractor)(nil)

// Extractor resolves X (Twitter) links and fetches tweet media without login.
type Extractor struct {
	client    *http.Client
	vxBase    string
	fxBase    string
	userAgent string
}

// New creates a cookie-free X (Twitter) extractor using the provided HTTP client.
func New(client *http.Client) *Extractor {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &Extractor{
		client:    client,
		vxBase:    defaultVxBase,
		fxBase:    defaultFxBase,
		userAgent: defaultAPIUserAgent,
	}
}

// Name returns "twitter".
func (e *Extractor) Name() string { return PlatformName }

// DisplayName returns "X".
func (e *Extractor) DisplayName() string { return PlatformDisplayName }

// Match checks whether text contains an X (Twitter) URL.
func (e *Extractor) Match(text string) (string, bool) {
	return ExtractURL(text)
}

var (
	rawURLRe     = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	digitsOnlyRe = regexp.MustCompile(`^\d+$`)
)

var twitterHosts = map[string]struct{}{
	"x.com":              {},
	"www.x.com":          {},
	"mobile.x.com":       {},
	"twitter.com":        {},
	"www.twitter.com":    {},
	"mobile.twitter.com": {},
	"fxtwitter.com":      {},
	"www.fxtwitter.com":  {},
	"vxtwitter.com":      {},
	"www.vxtwitter.com":  {},
	"fixupx.com":         {},
	"www.fixupx.com":     {},
	"fixvx.com":          {},
	"www.fixvx.com":      {},
}

var reservedPaths = map[string]struct{}{
	"home":          {},
	"explore":       {},
	"search":        {},
	"notifications": {},
	"messages":      {},
	"settings":      {},
	"i":             {},
	"intent":        {},
	"compose":       {},
	"hashtag":       {},
	"login":         {},
	"logout":        {},
	"signup":        {},
	"tos":           {},
	"privacy":       {},
	"share":         {},
	"download":      {},
}

// ExtractURL finds the first X (Twitter) URL in arbitrary text.
func ExtractURL(text string) (string, bool) {
	matches := rawURLRe.FindAllString(text, -1)
	for _, m := range matches {
		candidate := strings.TrimRight(m, ".,;!?)'\"")
		u, err := url.Parse(candidate)
		if err != nil || u.Host == "" {
			continue
		}
		if isTwitterHost(strings.ToLower(u.Hostname())) {
			return candidate, true
		}
	}
	return "", false
}

func isTwitterHost(host string) bool {
	_, ok := twitterHosts[host]
	return ok
}

// ParseTweetURL extracts the optional username and numeric tweet ID from a tweet URL.
func ParseTweetURL(rawURL string) (user string, id string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || !isTwitterHost(strings.ToLower(u.Hostname())) {
		return "", "", false
	}

	segs := splitPathSegments(u.Path)
	if len(segs) < 3 {
		return "", "", false
	}

	// /i/web/status/<id>
	if strings.EqualFold(segs[0], "i") && strings.EqualFold(segs[1], "web") &&
		len(segs) >= 4 && isStatusSegment(segs[2]) && digitsOnlyRe.MatchString(segs[3]) {
		return "", segs[3], true
	}

	// /i/status/<id>
	if strings.EqualFold(segs[0], "i") && isStatusSegment(segs[1]) && digitsOnlyRe.MatchString(segs[2]) {
		return "", segs[2], true
	}

	// /<user>/status/<id> or /<user>/statuses/<id>
	if isStatusSegment(segs[1]) && digitsOnlyRe.MatchString(segs[2]) {
		return segs[0], segs[2], true
	}

	return "", "", false
}

func isStatusSegment(s string) bool {
	return strings.EqualFold(s, "status") || strings.EqualFold(s, "statuses")
}

// ClassifyUnsupported returns a structured UnsupportedLinkError for non-tweet X URLs
// such as user profile pages.
func ClassifyUnsupported(rawURL string) error {
	if _, _, ok := ParseTweetURL(rawURL); ok {
		return nil
	}
	u, err := url.Parse(rawURL)
	if err != nil || !isTwitterHost(strings.ToLower(u.Hostname())) {
		return extractor.ErrUnsupportedLink
	}

	segs := splitPathSegments(u.Path)
	if len(segs) == 0 {
		return extractor.ErrUnsupportedLink
	}
	first := strings.ToLower(segs[0])
	if _, reserved := reservedPaths[first]; reserved {
		return extractor.ErrUnsupportedLink
	}

	return &extractor.UnsupportedLinkError{
		Platform: PlatformName,
		Kind:     "profile",
	}
}

// Resolve extracts a canonical tweet Ref from input text or URL.
func (e *Extractor) Resolve(_ context.Context, input string) (extractor.Ref, error) {
	rawURL, ok := ExtractURL(input)
	if !ok {
		return extractor.Ref{}, extractor.ErrUnsupportedLink
	}
	if _, id, ok := ParseTweetURL(rawURL); ok {
		return extractor.Ref{
			Platform: PlatformName,
			PostID:   id,
			RawURL:   rawURL,
		}, nil
	}
	if err := ClassifyUnsupported(rawURL); err != nil {
		return extractor.Ref{}, err
	}
	return extractor.Ref{}, extractor.ErrUnsupportedLink
}

// Extract fetches tweet metadata and media URLs using vxtwitter (primary) and fxtwitter (fallback).
func (e *Extractor) Extract(ctx context.Context, postID string) (*extractor.Post, error) {
	id := strings.TrimSpace(postID)
	if !digitsOnlyRe.MatchString(id) {
		return nil, extractor.ErrNotFound
	}

	post, primaryErr := e.fetchFromVxTwitter(ctx, "Twitter", id)
	if primaryErr == nil && post != nil && len(post.Items) > 0 {
		return post, nil
	}

	fallbackPost, fallbackErr := e.fetchFromFxTwitter(ctx, "i", id)
	if fallbackErr == nil && fallbackPost != nil && len(fallbackPost.Items) > 0 {
		return fallbackPost, nil
	}

	if errors.Is(primaryErr, extractor.ErrEmptyMedia) || errors.Is(fallbackErr, extractor.ErrEmptyMedia) {
		return nil, extractor.ErrEmptyMedia
	}
	if errors.Is(primaryErr, extractor.ErrNotFound) || errors.Is(fallbackErr, extractor.ErrNotFound) {
		return nil, extractor.ErrNotFound
	}
	if primaryErr != nil {
		return nil, fmt.Errorf("vxtwitter(%v), fxtwitter(%v): %w", primaryErr, fallbackErr, extractor.ErrParseFailed)
	}
	return nil, extractor.ErrEmptyMedia
}

func (e *Extractor) downloadHeaders() map[string]string {
	return map[string]string{
		"User-Agent": defaultMediaUserAgent,
		"Referer":    defaultReferer,
	}
}

// --- Primary Channel: api.vxtwitter.com ---

type vxTweet struct {
	TweetID        string        `json:"tweetID"`
	Text           string        `json:"text"`
	UserName       string        `json:"user_name"`
	UserScreenName string        `json:"user_screen_name"`
	TweetURL       string        `json:"tweetURL"`
	MediaURLs      []string      `json:"mediaURLs"`
	MediaExtended  []vxMediaItem `json:"media_extended"`
	QRT            *vxTweet      `json:"qrt"`
}

type vxMediaItem struct {
	Type           string `json:"type"`
	URL            string `json:"url"`
	ThumbnailURL   string `json:"thumbnail_url"`
	DurationMillis int    `json:"duration_millis"`
	Size           struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"size"`
}

func (e *Extractor) fetchFromVxTwitter(ctx context.Context, user, tweetID string) (*extractor.Post, error) {
	if strings.TrimSpace(user) == "" {
		user = "Twitter"
	}
	endpoint := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(e.vxBase, "/"), url.PathEscape(user), url.PathEscape(tweetID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", e.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, extractor.ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vxtwitter status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var parsed vxTweet
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode vxtwitter json: %w", err)
	}
	if parsed.TweetID == "" && parsed.Text == "" && len(parsed.MediaExtended) == 0 && len(parsed.MediaURLs) == 0 && parsed.QRT == nil {
		return nil, extractor.ErrNotFound
	}

	post := buildPostFromVx(tweetID, &parsed, e.downloadHeaders())
	if len(post.Items) == 0 {
		return nil, extractor.ErrEmptyMedia
	}
	return post, nil
}

func buildPostFromVx(fallbackID string, t *vxTweet, headers map[string]string) *extractor.Post {
	id := strings.TrimSpace(t.TweetID)
	if id == "" {
		id = fallbackID
	}

	items := extractVxMedia(t, headers)
	if len(items) == 0 && t.QRT != nil {
		items = extractVxMedia(t.QRT, headers)
	}

	return &extractor.Post{
		Platform:     PlatformName,
		PostID:       id,
		Author:       formatAuthor(t.UserName, t.UserScreenName),
		Desc:         strings.TrimSpace(t.Text),
		CanonicalURL: canonicalTweetURL(t.UserScreenName, id),
		Headers:      extractor.CloneHeaders(headers),
		Items:        items,
	}
}

func extractVxMedia(t *vxTweet, headers map[string]string) []extractor.MediaItem {
	if t == nil {
		return nil
	}
	if len(t.MediaExtended) > 0 {
		items := make([]extractor.MediaItem, 0, len(t.MediaExtended))
		for _, m := range t.MediaExtended {
			mediaURL := strings.TrimSpace(m.URL)
			if !isHTTPURL(mediaURL) {
				continue
			}
			kind := strings.ToLower(strings.TrimSpace(m.Type))
			switch kind {
			case "video", "gif":
				var covers []string
				if isHTTPURL(strings.TrimSpace(m.ThumbnailURL)) {
					covers = []string{strings.TrimSpace(m.ThumbnailURL)}
				}
				items = append(items, extractor.MediaItem{
					Type:       extractor.MediaTypeVideo,
					URLs:       []string{mediaURL},
					CoverURLs:  covers,
					Headers:    extractor.CloneHeaders(headers),
					Width:      m.Size.Width,
					Height:     m.Size.Height,
					DurationMs: m.DurationMillis,
				})
			default:
				items = append(items, extractor.MediaItem{
					Type:    extractor.MediaTypeImage,
					URLs:    []string{mediaURL},
					Headers: extractor.CloneHeaders(headers),
					Width:   m.Size.Width,
					Height:  m.Size.Height,
				})
			}
		}
		if len(items) > 0 {
			return items
		}
	}

	if len(t.MediaURLs) > 0 {
		items := make([]extractor.MediaItem, 0, len(t.MediaURLs))
		for _, raw := range t.MediaURLs {
			mediaURL := strings.TrimSpace(raw)
			if !isHTTPURL(mediaURL) {
				continue
			}
			mType := extractor.MediaTypeImage
			if looksLikeVideoURL(mediaURL) {
				mType = extractor.MediaTypeVideo
			}
			items = append(items, extractor.MediaItem{
				Type:    mType,
				URLs:    []string{mediaURL},
				Headers: extractor.CloneHeaders(headers),
			})
		}
		return items
	}
	return nil
}

// --- Fallback Channel: api.fxtwitter.com ---

type fxResponse struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Tweet   *fxTweet `json:"tweet"`
}

type fxTweet struct {
	ID     string    `json:"id"`
	URL    string    `json:"url"`
	Text   string    `json:"text"`
	Author *fxAuthor `json:"author"`
	Media  *fxMedia  `json:"media"`
	Quote  *fxTweet  `json:"quote"`
}

type fxAuthor struct {
	Name       string `json:"name"`
	ScreenName string `json:"screen_name"`
}

type fxMedia struct {
	All    []fxMediaItem `json:"all"`
	Photos []fxMediaItem `json:"photos"`
	Videos []fxMediaItem `json:"videos"`
}

type fxMediaItem struct {
	Type         string  `json:"type"`
	URL          string  `json:"url"`
	ThumbnailURL string  `json:"thumbnail_url"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	Duration     float64 `json:"duration"`
}

func (e *Extractor) fetchFromFxTwitter(ctx context.Context, user, tweetID string) (*extractor.Post, error) {
	if strings.TrimSpace(user) == "" {
		user = "i"
	}
	endpoint := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(e.fxBase, "/"), url.PathEscape(user), url.PathEscape(tweetID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", e.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, extractor.ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fxtwitter status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var parsed fxResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode fxtwitter json: %w", err)
	}
	if parsed.Code == http.StatusNotFound || parsed.Tweet == nil {
		return nil, extractor.ErrNotFound
	}

	post := buildPostFromFx(tweetID, parsed.Tweet, e.downloadHeaders())
	if len(post.Items) == 0 {
		return nil, extractor.ErrEmptyMedia
	}
	return post, nil
}

func buildPostFromFx(fallbackID string, t *fxTweet, headers map[string]string) *extractor.Post {
	id := strings.TrimSpace(t.ID)
	if id == "" {
		id = fallbackID
	}

	var authorName, screenName string
	if t.Author != nil {
		authorName = t.Author.Name
		screenName = t.Author.ScreenName
	}

	items := extractFxMedia(t.Media, headers)
	if len(items) == 0 && t.Quote != nil {
		items = extractFxMedia(t.Quote.Media, headers)
	}

	return &extractor.Post{
		Platform:     PlatformName,
		PostID:       id,
		Author:       formatAuthor(authorName, screenName),
		Desc:         strings.TrimSpace(t.Text),
		CanonicalURL: canonicalTweetURL(screenName, id),
		Headers:      extractor.CloneHeaders(headers),
		Items:        items,
	}
}

func extractFxMedia(m *fxMedia, headers map[string]string) []extractor.MediaItem {
	if m == nil {
		return nil
	}

	source := m.All
	if len(source) == 0 {
		source = make([]fxMediaItem, 0, len(m.Photos)+len(m.Videos))
		for _, p := range m.Photos {
			if p.Type == "" {
				p.Type = "photo"
			}
			source = append(source, p)
		}
		for _, v := range m.Videos {
			if v.Type == "" {
				v.Type = "video"
			}
			source = append(source, v)
		}
	}

	items := make([]extractor.MediaItem, 0, len(source))
	for _, entry := range source {
		mediaURL := strings.TrimSpace(entry.URL)
		if !isHTTPURL(mediaURL) {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(entry.Type))
		switch kind {
		case "video", "gif":
			var covers []string
			if isHTTPURL(strings.TrimSpace(entry.ThumbnailURL)) {
				covers = []string{strings.TrimSpace(entry.ThumbnailURL)}
			}
			items = append(items, extractor.MediaItem{
				Type:       extractor.MediaTypeVideo,
				URLs:       []string{mediaURL},
				CoverURLs:  covers,
				Headers:    extractor.CloneHeaders(headers),
				Width:      entry.Width,
				Height:     entry.Height,
				DurationMs: int(entry.Duration * 1000),
			})
		default:
			items = append(items, extractor.MediaItem{
				Type:    extractor.MediaTypeImage,
				URLs:    []string{mediaURL},
				Headers: extractor.CloneHeaders(headers),
				Width:   entry.Width,
				Height:  entry.Height,
			})
		}
	}
	return items
}

// --- Helpers ---

func canonicalTweetURL(screenName, tweetID string) string {
	sn := strings.TrimPrefix(strings.TrimSpace(screenName), "@")
	if sn == "" {
		return "https://x.com/i/status/" + tweetID
	}
	return fmt.Sprintf("https://x.com/%s/status/%s", sn, tweetID)
}

func formatAuthor(name, screenName string) string {
	n := strings.TrimSpace(name)
	sn := strings.TrimPrefix(strings.TrimSpace(screenName), "@")
	switch {
	case n != "" && sn != "":
		return fmt.Sprintf("%s (@%s)", n, sn)
	case n != "":
		return n
	case sn != "":
		return "@" + sn
	default:
		return ""
	}
}

func splitPathSegments(p string) []string {
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func looksLikeVideoURL(raw string) bool {
	lower := strings.ToLower(raw)
	if idx := strings.IndexAny(lower, "?#"); idx >= 0 {
		lower = lower[:idx]
	}
	return strings.HasSuffix(lower, ".mp4") || strings.HasSuffix(lower, ".mov") || strings.Contains(lower, "video.twimg.com")
}
