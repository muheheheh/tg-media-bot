package douyin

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
	// PlatformName is the unique identifier for the Douyin extractor.
	PlatformName = "douyin"
	// PlatformDisplayName is the human-readable platform label.
	PlatformDisplayName = "Douyin"

	defaultMobileUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
	defaultReferer  = "https://www.douyin.com/"
	amemvDetailURL  = "https://api.amemv.com/aweme/v1/aweme/detail/?aweme_id=%s&aid=6383&device_platform=web&version_code=190500&version_name=19.5.0"
	iesShareURL     = "https://www.iesdouyin.com/share/%s/%s/"
)

var _ extractor.Extractor = (*Parser)(nil)

// Parser resolves Douyin share links and fetches media metadata without login.
type Parser struct {
	client    *http.Client
	amemvBase string
	iesBase   string
	userAgent string
}

// NewParser creates a Douyin extractor using the provided HTTP client (or a sensible default).
func NewParser(client *http.Client) *Parser {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &Parser{
		client:    client,
		amemvBase: amemvDetailURL,
		iesBase:   iesShareURL,
		userAgent: defaultMobileUA,
	}
}

// Name returns "douyin".
func (p *Parser) Name() string { return PlatformName }

// DisplayName returns "Douyin".
func (p *Parser) DisplayName() string { return PlatformDisplayName }

// Match checks whether text contains a Douyin URL.
func (p *Parser) Match(text string) (string, bool) {
	return ExtractURL(text)
}

var (
	rawURLRe     = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	workPathIDRe = regexp.MustCompile(`/(?:share/)?(?:video|note|slides)/(\d+)`)
	digitsOnlyRe = regexp.MustCompile(`^\d+$`)
)

// ExtractURL finds the first Douyin-related URL in arbitrary share text,
// cleanly stopping before glued Chinese characters or trailing punctuation.
func ExtractURL(text string) (string, bool) {
	matches := rawURLRe.FindAllString(text, -1)
	for _, m := range matches {
		candidate := strings.TrimRight(m, ".,;!?)'\"")
		u, err := url.Parse(candidate)
		if err != nil || u.Host == "" {
			continue
		}
		if isDouyinHost(strings.ToLower(u.Hostname())) {
			return candidate, true
		}
	}
	return "", false
}

func isDouyinHost(host string) bool {
	return host == "douyin.com" ||
		strings.HasSuffix(host, ".douyin.com") ||
		host == "iesdouyin.com" ||
		strings.HasSuffix(host, ".iesdouyin.com") ||
		host == "webcast.amemv.com"
}

// ClassifyUnsupported checks if a Douyin URL is a known non-work page
// (user profile, collection/mix, or livestream).
func ClassifyUnsupported(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(u.Path)

	if host == "live.douyin.com" || host == "webcast.amemv.com" || strings.Contains(path, "/live/") || strings.HasPrefix(path, "/follow/live") {
		return &extractor.UnsupportedLinkError{
			Platform: PlatformName,
			Kind:     "live",
			Reason:   "Douyin live streams are not supported. Please send a specific video or image post link.",
		}
	}
	if strings.Contains(path, "/user/") || strings.Contains(path, "/share/user/") {
		return &extractor.UnsupportedLinkError{
			Platform: PlatformName,
			Kind:     "user",
			Reason:   "Douyin user profiles are not supported. Please send a specific video or image post link.",
		}
	}
	if strings.Contains(path, "/collection/") || strings.Contains(path, "/share/mix/") || strings.Contains(path, "/mix/") {
		return &extractor.UnsupportedLinkError{
			Platform: PlatformName,
			Kind:     "collection",
			Reason:   "Douyin collections are not supported. Please send a single video or image post link.",
		}
	}
	return nil
}

// ExtractAwemeID extracts a numeric aweme_id from a resolved Douyin URL.
func ExtractAwemeID(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	if modalID := strings.TrimSpace(u.Query().Get("modal_id")); digitsOnlyRe.MatchString(modalID) {
		return modalID, true
	}
	if m := workPathIDRe.FindStringSubmatch(u.Path); len(m) == 2 {
		return m[1], true
	}
	return "", false
}

// Resolve takes raw share text or a URL, resolves short links if needed,
// rejects unsupported link types, and returns a canonical Ref.
func (p *Parser) Resolve(ctx context.Context, input string) (extractor.Ref, error) {
	rawURL, ok := ExtractURL(input)
	if !ok {
		return extractor.Ref{}, extractor.ErrUnsupportedLink
	}
	if err := ClassifyUnsupported(rawURL); err != nil {
		return extractor.Ref{}, err
	}
	if id, ok := ExtractAwemeID(rawURL); ok {
		return extractor.Ref{
			Platform: PlatformName,
			PostID:   id,
			RawURL:   rawURL,
		}, nil
	}

	resolvedURL, err := p.followRedirects(ctx, rawURL)
	if err != nil {
		return extractor.Ref{}, fmt.Errorf("resolve short link: %w", err)
	}
	if err := ClassifyUnsupported(resolvedURL); err != nil {
		return extractor.Ref{}, err
	}
	if id, ok := ExtractAwemeID(resolvedURL); ok {
		return extractor.Ref{
			Platform: PlatformName,
			PostID:   id,
			RawURL:   rawURL,
		}, nil
	}
	return extractor.Ref{}, extractor.ErrNotFound
}

func (p *Parser) followRedirects(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", p.userAgent)

	// Clone client to avoid mutating shared client and stop after reasonable hops.
	c := *p.client
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		req.Header.Set("User-Agent", p.userAgent)
		return nil
	}

	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4096)

	if resp.Request != nil && resp.Request.URL != nil {
		return resp.Request.URL.String(), nil
	}
	return rawURL, nil
}

// Extract fetches a Douyin post directly by aweme_id using primary + fallback channels.
func (p *Parser) Extract(ctx context.Context, postID string) (*extractor.Post, error) {
	post, primaryErr := p.fetchFromAmemv(ctx, postID)
	if primaryErr == nil && post != nil && len(post.Items) > 0 {
		return post, nil
	}

	fallbackPost, fallbackErr := p.fetchFromIESShare(ctx, postID)
	if fallbackErr == nil && fallbackPost != nil && len(fallbackPost.Items) > 0 {
		return fallbackPost, nil
	}

	if primaryErr != nil {
		return nil, fmt.Errorf("primary(%v), fallback(%v): %w", primaryErr, fallbackErr, extractor.ErrNotFound)
	}
	return nil, extractor.ErrEmptyMedia
}

func (p *Parser) downloadHeaders() map[string]string {
	ua := p.userAgent
	if ua == "" {
		ua = defaultMobileUA
	}
	return map[string]string{
		"User-Agent": ua,
		"Referer":    defaultReferer,
	}
}

// --- Primary Channel: amemv detail API ---

type amemvResponse struct {
	StatusCode  int          `json:"status_code"`
	AwemeDetail *awemeDetail `json:"aweme_detail"`
}

type awemeDetail struct {
	AwemeID string       `json:"aweme_id"`
	Desc    string       `json:"desc"`
	Author  *awemeAuthor `json:"author"`
	Video   *awemeVideo  `json:"video"`
	Images  []awemeImage `json:"images"`
	Music   *awemeMusic  `json:"music"`
}

type awemeAuthor struct {
	Nickname string `json:"nickname"`
}

type awemeURLAddr struct {
	URI     string   `json:"uri"`
	URLList []string `json:"url_list"`
	Width   int      `json:"width"`
	Height  int      `json:"height"`
}

type awemeBitRate struct {
	BitRate  int           `json:"bit_rate"`
	PlayAddr *awemeURLAddr `json:"play_addr"`
}

type awemeVideo struct {
	PlayAddr     *awemeURLAddr  `json:"play_addr"`
	DownloadAddr *awemeURLAddr  `json:"download_addr"`
	BitRate      []awemeBitRate `json:"bit_rate"`
	Cover        *awemeURLAddr  `json:"cover"`
	OriginCover  *awemeURLAddr  `json:"origin_cover"`
	Width        int            `json:"width"`
	Height       int            `json:"height"`
	Duration     int            `json:"duration"`
}

type awemeImage struct {
	URI     string      `json:"uri"`
	URLList []string    `json:"url_list"`
	Width   int         `json:"width"`
	Height  int         `json:"height"`
	Video   *awemeVideo `json:"video"`
}

type awemeMusic struct {
	Title   string        `json:"title"`
	Author  string        `json:"author"`
	PlayURL *awemeURLAddr `json:"play_url"`
}

func (p *Parser) fetchFromAmemv(ctx context.Context, awemeID string) (*extractor.Post, error) {
	endpoint := fmt.Sprintf(p.amemvBase, url.QueryEscape(awemeID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("amemv status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var parsed amemvResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode amemv json: %w", err)
	}
	if parsed.AwemeDetail == nil {
		return nil, extractor.ErrNotFound
	}
	return buildPostFromDetail(awemeID, parsed.AwemeDetail, p.downloadHeaders()), nil
}

// --- Fallback Channel: iesdouyin share page (_ROUTER_DATA) ---

func (p *Parser) fetchFromIESShare(ctx context.Context, awemeID string) (*extractor.Post, error) {
	var lastErr error
	for _, kind := range []string{"video", "note"} {
		endpoint := fmt.Sprintf(p.iesBase, kind, url.PathEscape(awemeID))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", p.userAgent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")

		resp, err := p.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("iesdouyin %s status %d", kind, resp.StatusCode)
			continue
		}

		post, err := parseRouterDataHTMLWithHeaders(awemeID, string(body), p.downloadHeaders())
		if err == nil && post != nil && len(post.Items) > 0 {
			return post, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = extractor.ErrNotFound
	}
	return nil, lastErr
}

// ParseRouterDataHTML extracts a Post from iesdouyin share HTML containing window._ROUTER_DATA.
func ParseRouterDataHTML(awemeID, html string) (*extractor.Post, error) {
	return parseRouterDataHTMLWithHeaders(awemeID, html, map[string]string{
		"User-Agent": defaultMobileUA,
		"Referer":    defaultReferer,
	})
}

func parseRouterDataHTMLWithHeaders(awemeID, html string, headers map[string]string) (*extractor.Post, error) {
	rawJSON, ok := extractRouterDataJSON(html)
	if !ok {
		return nil, fmt.Errorf("window._ROUTER_DATA not found: %w", extractor.ErrParseFailed)
	}

	var root struct {
		LoaderData map[string]json.RawMessage `json:"loaderData"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &root); err != nil {
		return nil, fmt.Errorf("unmarshal router data: %w", extractor.ErrParseFailed)
	}

	for _, pageRaw := range root.LoaderData {
		var page struct {
			VideoInfoRes *struct {
				ItemList []awemeDetail `json:"item_list"`
			} `json:"videoInfoRes"`
		}
		if err := json.Unmarshal(pageRaw, &page); err != nil {
			continue
		}
		if page.VideoInfoRes != nil && len(page.VideoInfoRes.ItemList) > 0 {
			detail := page.VideoInfoRes.ItemList[0]
			return buildPostFromDetail(awemeID, &detail, headers), nil
		}
	}
	return nil, extractor.ErrNotFound
}

func extractRouterDataJSON(html string) (string, bool) {
	const marker = "window._ROUTER_DATA"
	idx := strings.Index(html, marker)
	if idx < 0 {
		return "", false
	}
	rest := html[idx+len(marker):]
	eq := strings.IndexByte(rest, '=')
	if eq < 0 {
		return "", false
	}
	rest = strings.TrimSpace(rest[eq+1:])
	if !strings.HasPrefix(rest, "{") {
		return "", false
	}

	// Find balanced JSON object respecting string escapes.
	depth := 0
	inStr := false
	escaped := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return rest[:i+1], true
			}
		}
	}
	return "", false
}

// --- Shared Conversion Logic ---

func buildPostFromDetail(fallbackID string, d *awemeDetail, headers map[string]string) *extractor.Post {
	id := strings.TrimSpace(d.AwemeID)
	if id == "" {
		id = fallbackID
	}
	author := ""
	if d.Author != nil {
		author = strings.TrimSpace(d.Author.Nickname)
	}

	post := &extractor.Post{
		Platform:     PlatformName,
		PostID:       id,
		Author:       author,
		Desc:         strings.TrimSpace(d.Desc),
		CanonicalURL: "https://www.douyin.com/video/" + id,
		Headers:      extractor.CloneHeaders(headers),
	}

	if len(d.Images) > 0 {
		post.CanonicalURL = "https://www.douyin.com/note/" + id
		for _, img := range d.Images {
			if img.Video != nil {
				vURLs := collectVideoURLs(img.Video)
				if len(vURLs) > 0 {
					w, h := img.Video.Width, img.Video.Height
					if w == 0 && img.Video.PlayAddr != nil {
						w, h = img.Video.PlayAddr.Width, img.Video.PlayAddr.Height
					}
					if w == 0 {
						w, h = img.Width, img.Height
					}
					cover := nonEmptyURLs(img.URLList)
					if len(cover) == 0 {
						cover = collectCoverURLs(img.Video)
					}
					post.Items = append(post.Items, extractor.MediaItem{
						Type:       extractor.MediaTypeVideo,
						URLs:       vURLs,
						CoverURLs:  cover,
						Headers:    extractor.CloneHeaders(headers),
						Width:      w,
						Height:     h,
						DurationMs: img.Video.Duration,
						IsLive:     true,
					})
					continue
				}
			}

			urls := nonEmptyURLs(img.URLList)
			if len(urls) > 0 {
				post.Items = append(post.Items, extractor.MediaItem{
					Type:    extractor.MediaTypeImage,
					URLs:    urls,
					Headers: extractor.CloneHeaders(headers),
					Width:   img.Width,
					Height:  img.Height,
				})
			}
		}
	} else if d.Video != nil {
		vURLs := collectVideoURLs(d.Video)
		if len(vURLs) > 0 {
			w, h := d.Video.Width, d.Video.Height
			if w == 0 && d.Video.PlayAddr != nil {
				w, h = d.Video.PlayAddr.Width, d.Video.PlayAddr.Height
			}
			post.Items = append(post.Items, extractor.MediaItem{
				Type:       extractor.MediaTypeVideo,
				URLs:       vURLs,
				CoverURLs:  collectCoverURLs(d.Video),
				Headers:    extractor.CloneHeaders(headers),
				Width:      w,
				Height:     h,
				DurationMs: d.Video.Duration,
			})
		}
	}

	post.Audio = extractAudio(d, headers)
	return post
}

func collectVideoURLs(v *awemeVideo) []string {
	if v == nil {
		return nil
	}
	var raw []string
	// Prefer highest bitrate stream if available, then play_addr, then download_addr.
	bestIdx := -1
	bestBR := -1
	for i, br := range v.BitRate {
		if br.PlayAddr != nil && len(br.PlayAddr.URLList) > 0 && br.BitRate > bestBR {
			bestBR = br.BitRate
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		raw = append(raw, v.BitRate[bestIdx].PlayAddr.URLList...)
	}
	if v.PlayAddr != nil {
		raw = append(raw, v.PlayAddr.URLList...)
	}
	if v.DownloadAddr != nil {
		raw = append(raw, v.DownloadAddr.URLList...)
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, u := range raw {
		u = strings.TrimSpace(u)
		if u == "" || !strings.HasPrefix(u, "http") {
			continue
		}
		// Remove watermark path segment if present.
		u = strings.ReplaceAll(u, "/playwm/", "/play/")
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

func collectCoverURLs(v *awemeVideo) []string {
	if v == nil {
		return nil
	}
	var out []string
	if v.OriginCover != nil {
		out = append(out, nonEmptyURLs(v.OriginCover.URLList)...)
	}
	if v.Cover != nil {
		out = append(out, nonEmptyURLs(v.Cover.URLList)...)
	}
	return out
}

func extractAudio(d *awemeDetail, headers map[string]string) *extractor.AudioInfo {
	var title, author string
	var urls []string

	if d.Music != nil {
		title = strings.TrimSpace(d.Music.Title)
		author = strings.TrimSpace(d.Music.Author)
		if d.Music.PlayURL != nil {
			urls = append(urls, nonEmptyURLs(d.Music.PlayURL.URLList)...)
			if u := strings.TrimSpace(d.Music.PlayURL.URI); strings.HasPrefix(u, "http") {
				urls = append(urls, u)
			}
		}
	}

	// Fallback for image/slides posts where music.play_url is empty
	// and video.play_addr holds the direct audio URL.
	if len(urls) == 0 && d.Video != nil && d.Video.PlayAddr != nil {
		if isDirectAudioURL(d.Video.PlayAddr.URI) {
			urls = append(urls, strings.TrimSpace(d.Video.PlayAddr.URI))
		}
		for _, u := range d.Video.PlayAddr.URLList {
			if isDirectAudioURL(u) {
				urls = append(urls, strings.TrimSpace(u))
			}
		}
	}

	urls = dedupeStrings(urls)
	if len(urls) == 0 {
		return nil
	}
	if title == "" {
		title = "Douyin Audio"
	}
	if author == "" && d.Author != nil {
		author = strings.TrimSpace(d.Author.Nickname)
	}
	return &extractor.AudioInfo{
		Title:   title,
		Author:  author,
		URLs:    urls,
		Headers: extractor.CloneHeaders(headers),
	}
}

func isDirectAudioURL(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return false
	}
	if strings.Contains(s, "/ies-music/") {
		return true
	}
	pathOnly := s
	if idx := strings.IndexAny(pathOnly, "?#"); idx >= 0 {
		pathOnly = pathOnly[:idx]
	}
	for _, ext := range []string{".mp3", ".m4a", ".aac", ".ogg"} {
		if strings.HasSuffix(pathOnly, ext) {
			return true
		}
	}
	return false
}

func nonEmptyURLs(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
			out = append(out, s)
		}
	}
	return dedupeStrings(out)
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
