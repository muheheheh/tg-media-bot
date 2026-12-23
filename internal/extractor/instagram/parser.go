package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
)

const (
	// PlatformName is the unique identifier for the Instagram extractor.
	PlatformName = "instagram"
	// PlatformDisplayName is the human-readable platform label.
	PlatformDisplayName = "Instagram"

	defaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	defaultBaseURL   = "https://www.instagram.com"
	defaultReferer   = "https://www.instagram.com/"
	defaultIGAppID   = "936619743392459"

	defaultCSRFTTL = 20 * time.Minute
	maxKindHints   = 256
)

var defaultDocIDs = []string{
	"8845758582119845",
	"10015901848480474",
}

var _ extractor.Extractor = (*Extractor)(nil)

// Extractor resolves Instagram post and reel links and fetches media without login or manual cookies.
type Extractor struct {
	client    *http.Client
	baseURL   string
	userAgent string
	appID     string
	docIDs    []string
	csrfTTL   time.Duration
	now       func() time.Time

	mu            sync.Mutex
	jar           http.CookieJar
	csrfToken     string
	csrfFetchedAt time.Time
	kindHints     map[string]string
}

// New creates a cookie-free Instagram extractor using the provided HTTP client.
func New(client *http.Client) *Extractor {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	jar, _ := cookiejar.New(nil)
	return &Extractor{
		client:    client,
		baseURL:   defaultBaseURL,
		userAgent: defaultUserAgent,
		appID:     defaultIGAppID,
		docIDs:    append([]string(nil), defaultDocIDs...),
		csrfTTL:   defaultCSRFTTL,
		now:       time.Now,
		jar:       jar,
		kindHints: make(map[string]string),
	}
}

// Name returns "instagram".
func (e *Extractor) Name() string { return PlatformName }

// DisplayName returns "Instagram".
func (e *Extractor) DisplayName() string { return PlatformDisplayName }

// Match checks whether text contains an Instagram URL.
func (e *Extractor) Match(text string) (string, bool) {
	return ExtractURL(text)
}

var (
	rawURLRe    = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	shortcodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{5,}$`)
	csrfHTMLRe  = regexp.MustCompile(`"csrf_token"\s*:\s*"([^"]+)"`)
	embedImgRe  = regexp.MustCompile(`(?is)<img[^>]+class="[^"]*EmbeddedMediaImage[^"]*"[^>]+src="([^"]+)"`)
	embedImgAlt = regexp.MustCompile(`(?is)<img[^>]+src="([^"]+)"[^>]+class="[^"]*EmbeddedMediaImage[^"]*"`)
	embedUserRe = regexp.MustCompile(`(?is)<span[^>]+class="[^"]*UsernameText[^"]*"[^>]*>([^<]+)</span>`)
	ogImageRe   = regexp.MustCompile(`(?is)<meta[^>]+property="og:image"[^>]+content="([^"]+)"`)
	ogVideoRe   = regexp.MustCompile(`(?is)<meta[^>]+property="og:video(?::secure_url)?"[^>]+content="([^"]+)"`)
	ogTitleRe   = regexp.MustCompile(`(?is)<meta[^>]+property="og:title"[^>]+content="([^"]+)"`)
	ogDescRe    = regexp.MustCompile(`(?is)<meta[^>]+property="og:description"[^>]+content="([^"]+)"`)
	videoURLRe  = regexp.MustCompile(`\\?"video_url\\?"\s*:\s*\\?"(https?:[^"\\]+(?:\\.[^"\\]*)*)\\?"`)
)

var instagramHosts = map[string]struct{}{
	"instagram.com":     {},
	"www.instagram.com": {},
	"m.instagram.com":   {},
	"instagr.am":        {},
	"www.instagr.am":    {},
}

var reservedPaths = map[string]struct{}{
	"explore":   {},
	"accounts":  {},
	"direct":    {},
	"about":     {},
	"legal":     {},
	"developer": {},
	"graphql":   {},
	"api":       {},
	"static":    {},
	"session":   {},
	"challenge": {},
	"p":         {},
	"reel":      {},
	"reels":     {},
	"tv":        {},
	"stories":   {},
}

// ExtractURL finds the first Instagram URL in arbitrary text.
func ExtractURL(text string) (string, bool) {
	matches := rawURLRe.FindAllString(text, -1)
	for _, m := range matches {
		candidate := strings.TrimRight(m, ".,;!?)'\"")
		u, err := url.Parse(candidate)
		if err != nil || u.Host == "" {
			continue
		}
		if isInstagramHost(strings.ToLower(u.Hostname())) {
			return candidate, true
		}
	}
	return "", false
}

func isInstagramHost(host string) bool {
	_, ok := instagramHosts[host]
	return ok
}

// ParsePostURL extracts the post kind ("p", "reel", "reels", "tv") and shortcode
// from a supported Instagram URL.
func ParsePostURL(rawURL string) (kind string, shortcode string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || !isInstagramHost(strings.ToLower(u.Hostname())) {
		return "", "", false
	}

	segs := splitPathSegments(u.Path)
	if len(segs) >= 2 && isPostKindSegment(segs[0]) && shortcodeRe.MatchString(segs[1]) {
		return normalizeKind(segs[0]), segs[1], true
	}
	// Handle /<username>/p/<shortcode> or /<username>/reel/<shortcode>.
	if len(segs) >= 3 && isPostKindSegment(segs[1]) && shortcodeRe.MatchString(segs[2]) {
		return normalizeKind(segs[1]), segs[2], true
	}
	return "", "", false
}

func isPostKindSegment(s string) bool {
	switch strings.ToLower(s) {
	case "p", "reel", "reels", "tv":
		return true
	default:
		return false
	}
}

func normalizeKind(s string) string {
	switch strings.ToLower(s) {
	case "reel", "reels":
		return "reel"
	default:
		return "p"
	}
}

// ClassifyUnsupported returns a structured UnsupportedLinkError for Instagram Stories
// or user profile links.
func ClassifyUnsupported(rawURL string) error {
	if _, _, ok := ParsePostURL(rawURL); ok {
		return nil
	}
	u, err := url.Parse(rawURL)
	if err != nil || !isInstagramHost(strings.ToLower(u.Hostname())) {
		return extractor.ErrUnsupportedLink
	}

	segs := splitPathSegments(u.Path)
	if len(segs) == 0 {
		return extractor.ErrUnsupportedLink
	}

	first := strings.ToLower(segs[0])
	if first == "stories" {
		return &extractor.UnsupportedLinkError{
			Platform: PlatformName,
			Kind:     "story",
		}
	}
	if _, reserved := reservedPaths[first]; reserved {
		return extractor.ErrUnsupportedLink
	}

	return &extractor.UnsupportedLinkError{
		Platform: PlatformName,
		Kind:     "profile",
	}
}

// Resolve extracts a canonical Instagram Ref from input text or URL.
func (e *Extractor) Resolve(_ context.Context, input string) (extractor.Ref, error) {
	rawURL, ok := ExtractURL(input)
	if !ok {
		return extractor.Ref{}, extractor.ErrUnsupportedLink
	}
	if kind, shortcode, ok := ParsePostURL(rawURL); ok {
		e.rememberKind(shortcode, kind)
		return extractor.Ref{
			Platform: PlatformName,
			PostID:   shortcode,
			RawURL:   rawURL,
		}, nil
	}
	if err := ClassifyUnsupported(rawURL); err != nil {
		return extractor.Ref{}, err
	}
	return extractor.Ref{}, extractor.ErrUnsupportedLink
}

// Extract fetches Instagram post media via anonymous GraphQL (primary) with
// public embed page fallback.
func (e *Extractor) Extract(ctx context.Context, postID string) (*extractor.Post, error) {
	shortcode := strings.TrimSpace(postID)
	if !shortcodeRe.MatchString(shortcode) {
		return nil, extractor.ErrNotFound
	}

	post, gqlErr := e.fetchFromGraphQL(ctx, shortcode)
	if gqlErr == nil && post != nil && len(post.Items) > 0 {
		return post, nil
	}

	embedPost, embedErr := e.fetchFromEmbed(ctx, shortcode)
	if embedErr == nil && embedPost != nil && len(embedPost.Items) > 0 {
		return embedPost, nil
	}

	if errors.Is(gqlErr, extractor.ErrEmptyMedia) || errors.Is(embedErr, extractor.ErrEmptyMedia) {
		return nil, extractor.ErrEmptyMedia
	}
	if errors.Is(gqlErr, extractor.ErrNotFound) && errors.Is(embedErr, extractor.ErrNotFound) {
		return nil, extractor.ErrNotFound
	}
	if errors.Is(embedErr, extractor.ErrNotFound) {
		return nil, extractor.ErrNotFound
	}
	return nil, fmt.Errorf("graphql(%v), embed(%v): %w", gqlErr, embedErr, extractor.ErrParseFailed)
}

func (e *Extractor) downloadHeaders() map[string]string {
	ua := e.userAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	return map[string]string{
		"User-Agent": ua,
		"Referer":    defaultReferer,
	}
}

func (e *Extractor) rememberKind(shortcode, kind string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.kindHints) >= maxKindHints {
		clear(e.kindHints)
	}
	e.kindHints[shortcode] = kind
}

func (e *Extractor) lookupKind(shortcode string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.kindHints[shortcode]
}

func (e *Extractor) canonicalURL(shortcode, productType string) string {
	if strings.EqualFold(strings.TrimSpace(productType), "clips") || e.lookupKind(shortcode) == "reel" {
		return fmt.Sprintf("https://www.instagram.com/reel/%s/", shortcode)
	}
	return fmt.Sprintf("https://www.instagram.com/p/%s/", shortcode)
}

func (e *Extractor) sessionClient() *http.Client {
	e.mu.Lock()
	jar := e.jar
	e.mu.Unlock()

	c := *e.client
	c.Jar = jar
	return &c
}

func (e *Extractor) ensureCSRFToken(ctx context.Context, forceRefresh bool) (string, error) {
	e.mu.Lock()
	if !forceRefresh && e.csrfToken != "" && e.now().Sub(e.csrfFetchedAt) < e.csrfTTL {
		tok := e.csrfToken
		e.mu.Unlock()
		return tok, nil
	}
	if forceRefresh || e.jar == nil {
		e.jar, _ = cookiejar.New(nil)
		e.csrfToken = ""
	}
	jar := e.jar
	e.mu.Unlock()

	endpoint := strings.TrimRight(e.baseURL, "/") + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", e.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	c := *e.client
	c.Jar = jar

	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}

	var token string
	if u, err := url.Parse(endpoint); err == nil && jar != nil {
		for _, ck := range jar.Cookies(u) {
			if ck.Name == "csrftoken" && strings.TrimSpace(ck.Value) != "" {
				token = strings.TrimSpace(ck.Value)
				break
			}
		}
	}
	if token == "" {
		if m := csrfHTMLRe.FindSubmatch(body); len(m) == 2 {
			token = strings.TrimSpace(string(m[1]))
		}
	}
	if token == "" {
		return "", errors.New("csrftoken not found in anonymous homepage response")
	}

	e.mu.Lock()
	e.csrfToken = token
	e.csrfFetchedAt = e.now()
	e.mu.Unlock()
	return token, nil
}

// --- Channel 1: Anonymous GraphQL ---

type gqlResponse struct {
	Data *struct {
		XDTShortcodeMedia *igMediaNode `json:"xdt_shortcode_media"`
		ShortcodeMedia    *igMediaNode `json:"shortcode_media"`
	} `json:"data"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

type igMediaNode struct {
	Typename      string        `json:"__typename"`
	ID            string        `json:"id"`
	Shortcode     string        `json:"shortcode"`
	ProductType   string        `json:"product_type"`
	IsVideo       bool          `json:"is_video"`
	DisplayURL    string        `json:"display_url"`
	VideoURL      string        `json:"video_url"`
	VideoDuration float64       `json:"video_duration"`
	Dimensions    *igDimensions `json:"dimensions"`
	Owner         *igOwner      `json:"owner"`
	DisplayRes    []igResource  `json:"display_resources"`
	CaptionEdges  *igTextEdges  `json:"edge_media_to_caption"`
	SidecarEdges  *igNodeEdges  `json:"edge_sidecar_to_children"`
}

type igDimensions struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type igOwner struct {
	Username string `json:"username"`
	FullName string `json:"full_name"`
}

type igResource struct {
	Src          string `json:"src"`
	ConfigWidth  int    `json:"config_width"`
	ConfigHeight int    `json:"config_height"`
}

type igTextEdges struct {
	Edges []struct {
		Node struct {
			Text string `json:"text"`
		} `json:"node"`
	} `json:"edges"`
}

type igNodeEdges struct {
	Edges []struct {
		Node igMediaNode `json:"node"`
	} `json:"edges"`
}

func (e *Extractor) fetchFromGraphQL(ctx context.Context, shortcode string) (*extractor.Post, error) {
	csrfToken, err := e.ensureCSRFToken(ctx, false)
	if err != nil {
		return nil, err
	}

	var lastErr error
	for _, docID := range e.docIDs {
		post, statusCode, err := e.queryGraphQLDoc(ctx, shortcode, docID, csrfToken)
		if err == nil && post != nil && len(post.Items) > 0 {
			return post, nil
		}
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusTooManyRequests || statusCode == http.StatusForbidden {
			return nil, fmt.Errorf("graphql status %d", statusCode)
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = extractor.ErrNotFound
	}
	return nil, lastErr
}

func (e *Extractor) queryGraphQLDoc(ctx context.Context, shortcode, docID, csrfToken string) (*extractor.Post, int, error) {
	varsBytes, err := json.Marshal(map[string]string{"shortcode": shortcode})
	if err != nil {
		return nil, 0, err
	}

	form := url.Values{}
	form.Set("variables", string(varsBytes))
	form.Set("doc_id", docID)
	form.Set("fb_api_caller_class", "RelayModern")
	form.Set("fb_api_req_friendly_name", "PolarisPostActionLoadPostQueryQuery")

	endpoint := strings.TrimRight(e.baseURL, "/") + "/graphql/query"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", e.userAgent)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("X-IG-App-ID", e.appID)
	req.Header.Set("X-CSRFToken", csrfToken)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Origin", strings.TrimRight(e.baseURL, "/"))
	req.Header.Set("Referer", fmt.Sprintf("%s/p/%s/", strings.TrimRight(e.baseURL, "/"), url.PathEscape(shortcode)))

	resp, err := e.sessionClient().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("graphql status %d", resp.StatusCode)
	}

	var parsed gqlResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("decode graphql json: %w", err)
	}
	if parsed.Data == nil {
		return nil, resp.StatusCode, extractor.ErrNotFound
	}
	node := parsed.Data.XDTShortcodeMedia
	if node == nil {
		node = parsed.Data.ShortcodeMedia
	}
	if node == nil {
		return nil, resp.StatusCode, extractor.ErrNotFound
	}

	post := e.buildPostFromNode(shortcode, node)
	if len(post.Items) == 0 {
		return nil, resp.StatusCode, extractor.ErrEmptyMedia
	}
	return post, resp.StatusCode, nil
}

func (e *Extractor) buildPostFromNode(fallbackShortcode string, node *igMediaNode) *extractor.Post {
	shortcode := strings.TrimSpace(node.Shortcode)
	if shortcode == "" {
		shortcode = fallbackShortcode
	}
	headers := e.downloadHeaders()

	var author string
	if node.Owner != nil {
		author = formatOwner(node.Owner.FullName, node.Owner.Username)
	}

	var desc string
	if node.CaptionEdges != nil && len(node.CaptionEdges.Edges) > 0 {
		desc = strings.TrimSpace(node.CaptionEdges.Edges[0].Node.Text)
	}

	var items []extractor.MediaItem
	if node.SidecarEdges != nil && len(node.SidecarEdges.Edges) > 0 {
		for _, edge := range node.SidecarEdges.Edges {
			if item, ok := mediaItemFromNode(&edge.Node, headers); ok {
				items = append(items, item)
			}
		}
	} else if item, ok := mediaItemFromNode(node, headers); ok {
		items = append(items, item)
	}

	return &extractor.Post{
		Platform:     PlatformName,
		PostID:       shortcode,
		Author:       author,
		Desc:         desc,
		CanonicalURL: e.canonicalURL(shortcode, node.ProductType),
		Headers:      extractor.CloneHeaders(headers),
		Items:        items,
	}
}

func mediaItemFromNode(node *igMediaNode, headers map[string]string) (extractor.MediaItem, bool) {
	if node == nil {
		return extractor.MediaItem{}, false
	}

	var w, h int
	if node.Dimensions != nil {
		w = node.Dimensions.Width
		h = node.Dimensions.Height
	}

	if node.IsVideo && isHTTPURL(strings.TrimSpace(node.VideoURL)) {
		var covers []string
		if u := bestImageURL(node); u != "" {
			covers = []string{u}
		}
		return extractor.MediaItem{
			Type:       extractor.MediaTypeVideo,
			URLs:       []string{strings.TrimSpace(node.VideoURL)},
			CoverURLs:  covers,
			Headers:    extractor.CloneHeaders(headers),
			Width:      w,
			Height:     h,
			DurationMs: int(node.VideoDuration * 1000),
		}, true
	}

	imgURL := bestImageURL(node)
	if imgURL == "" {
		return extractor.MediaItem{}, false
	}
	return extractor.MediaItem{
		Type:    extractor.MediaTypeImage,
		URLs:    []string{imgURL},
		Headers: extractor.CloneHeaders(headers),
		Width:   w,
		Height:  h,
	}, true
}

func bestImageURL(node *igMediaNode) string {
	bestURL := strings.TrimSpace(node.DisplayURL)
	bestWidth := 0
	for _, res := range node.DisplayRes {
		src := strings.TrimSpace(res.Src)
		if isHTTPURL(src) && res.ConfigWidth >= bestWidth {
			bestWidth = res.ConfigWidth
			bestURL = src
		}
	}
	if isHTTPURL(bestURL) {
		return bestURL
	}
	return ""
}

// --- Channel 2: Public Embed Page Fallback ---

func (e *Extractor) fetchFromEmbed(ctx context.Context, shortcode string) (*extractor.Post, error) {
	endpoint := fmt.Sprintf("%s/p/%s/embed/captioned/", strings.TrimRight(e.baseURL, "/"), url.PathEscape(shortcode))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", e.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, extractor.ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embed status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	return e.parseEmbedHTML(shortcode, string(body))
}

func (e *Extractor) parseEmbedHTML(shortcode, pageHTML string) (*extractor.Post, error) {
	// 1. Try embedded structured JSON payloads first.
	if node := extractEmbedJSONNode(pageHTML); node != nil {
		post := e.buildPostFromNode(shortcode, node)
		if len(post.Items) > 0 {
			return post, nil
		}
	}

	// 2. Fall back to direct HTML/meta extraction.
	headers := e.downloadHeaders()
	var items []extractor.MediaItem

	if m := videoURLRe.FindStringSubmatch(pageHTML); len(m) == 2 {
		vURL := unescapeEmbeddedURL(m[1])
		if isHTTPURL(vURL) {
			var covers []string
			if imgURL := extractEmbedImageURL(pageHTML); imgURL != "" {
				covers = []string{imgURL}
			}
			items = append(items, extractor.MediaItem{
				Type:      extractor.MediaTypeVideo,
				URLs:      []string{vURL},
				CoverURLs: covers,
				Headers:   extractor.CloneHeaders(headers),
			})
		}
	}

	if len(items) == 0 {
		if m := ogVideoRe.FindStringSubmatch(pageHTML); len(m) == 2 {
			vURL := html.UnescapeString(strings.TrimSpace(m[1]))
			if isHTTPURL(vURL) {
				var covers []string
				if imgURL := extractEmbedImageURL(pageHTML); imgURL != "" {
					covers = []string{imgURL}
				}
				items = append(items, extractor.MediaItem{
					Type:      extractor.MediaTypeVideo,
					URLs:      []string{vURL},
					CoverURLs: covers,
					Headers:   extractor.CloneHeaders(headers),
				})
			}
		}
	}

	if len(items) == 0 {
		if imgURL := extractEmbedImageURL(pageHTML); imgURL != "" {
			items = append(items, extractor.MediaItem{
				Type:    extractor.MediaTypeImage,
				URLs:    []string{imgURL},
				Headers: extractor.CloneHeaders(headers),
			})
		}
	}

	if len(items) == 0 {
		return nil, extractor.ErrNotFound
	}

	var author string
	if m := embedUserRe.FindStringSubmatch(pageHTML); len(m) == 2 {
		author = "@" + strings.TrimPrefix(strings.TrimSpace(html.UnescapeString(m[1])), "@")
	} else if m := ogTitleRe.FindStringSubmatch(pageHTML); len(m) == 2 {
		author = strings.TrimSpace(html.UnescapeString(m[1]))
	}

	var desc string
	if m := ogDescRe.FindStringSubmatch(pageHTML); len(m) == 2 {
		desc = strings.TrimSpace(html.UnescapeString(m[1]))
	}

	return &extractor.Post{
		Platform:     PlatformName,
		PostID:       shortcode,
		Author:       author,
		Desc:         desc,
		CanonicalURL: e.canonicalURL(shortcode, ""),
		Headers:      extractor.CloneHeaders(headers),
		Items:        items,
	}, nil
}

func extractEmbedImageURL(pageHTML string) string {
	for _, re := range []*regexp.Regexp{embedImgRe, embedImgAlt, ogImageRe} {
		if m := re.FindStringSubmatch(pageHTML); len(m) == 2 {
			u := html.UnescapeString(strings.TrimSpace(m[1]))
			if isHTTPURL(u) {
				return u
			}
		}
	}
	return ""
}

func extractEmbedJSONNode(pageHTML string) *igMediaNode {
	// Case A: window.__additionalDataLoaded('extra', {...})
	if idx := strings.Index(pageHTML, "window.__additionalDataLoaded"); idx >= 0 {
		rest := pageHTML[idx:]
		if objStart := strings.IndexByte(rest, '{'); objStart >= 0 {
			if raw, ok := extractBalancedJSON(rest[objStart:]); ok {
				if node := decodeMediaWrapper(raw); node != nil {
					return node
				}
			}
		}
	}

	// Case B: direct JSON keys in raw HTML or escaped JS strings.
	for _, marker := range []string{`"gql_data":`, `"xdt_shortcode_media":`, `"shortcode_media":`} {
		if idx := strings.Index(pageHTML, marker); idx >= 0 {
			rest := strings.TrimSpace(pageHTML[idx+len(marker):])
			if strings.HasPrefix(rest, "{") {
				if raw, ok := extractBalancedJSON(rest); ok {
					if node := decodeMediaWrapper(raw); node != nil {
						return node
					}
				}
			}
		}
	}

	// Case C: JSON-string-escaped payload inside script (e.g. \"gql_data\":{...}).
	for _, marker := range []string{`\"gql_data\":`, `\"shortcode_media\":`} {
		if idx := strings.Index(pageHTML, marker); idx >= 0 {
			rest := strings.TrimSpace(pageHTML[idx+len(marker):])
			if strings.HasPrefix(rest, "{") {
				if raw, ok := extractBalancedEscapedJSON(rest); ok {
					unescaped := unescapeJSONStringLiteral(raw)
					if node := decodeMediaWrapper(unescaped); node != nil {
						return node
					}
				}
			}
		}
	}

	return nil
}

func decodeMediaWrapper(rawJSON string) *igMediaNode {
	var wrapper struct {
		ShortcodeMedia    *igMediaNode `json:"shortcode_media"`
		XDTShortcodeMedia *igMediaNode `json:"xdt_shortcode_media"`
		GraphQL           *struct {
			ShortcodeMedia *igMediaNode `json:"shortcode_media"`
		} `json:"graphql"`
		GQLData *struct {
			ShortcodeMedia *igMediaNode `json:"shortcode_media"`
		} `json:"gql_data"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &wrapper); err == nil {
		switch {
		case wrapper.XDTShortcodeMedia != nil:
			return wrapper.XDTShortcodeMedia
		case wrapper.ShortcodeMedia != nil:
			return wrapper.ShortcodeMedia
		case wrapper.GraphQL != nil && wrapper.GraphQL.ShortcodeMedia != nil:
			return wrapper.GraphQL.ShortcodeMedia
		case wrapper.GQLData != nil && wrapper.GQLData.ShortcodeMedia != nil:
			return wrapper.GQLData.ShortcodeMedia
		}
	}

	var direct igMediaNode
	if err := json.Unmarshal([]byte(rawJSON), &direct); err == nil {
		if direct.DisplayURL != "" || direct.VideoURL != "" || (direct.SidecarEdges != nil && len(direct.SidecarEdges.Edges) > 0) {
			return &direct
		}
	}
	return nil
}

func extractBalancedJSON(s string) (string, bool) {
	if !strings.HasPrefix(s, "{") {
		return "", false
	}
	depth := 0
	inStr := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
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
				return s[:i+1], true
			}
		}
	}
	return "", false
}

func extractBalancedEscapedJSON(s string) (string, bool) {
	if !strings.HasPrefix(s, "{") {
		return "", false
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1], true
			}
		}
	}
	return "", false
}

func unescapeJSONStringLiteral(raw string) string {
	var out string
	if err := json.Unmarshal([]byte(`"`+raw+`"`), &out); err == nil {
		return out
	}
	r := strings.NewReplacer(`\"`, `"`, `\/`, `/`, `\\`, `\`)
	return r.Replace(raw)
}

func unescapeEmbeddedURL(raw string) string {
	var out string
	if err := json.Unmarshal([]byte(`"`+raw+`"`), &out); err == nil {
		return html.UnescapeString(strings.TrimSpace(out))
	}
	r := strings.NewReplacer(`\/`, `/`, `\u0026`, `&`, `\u002F`, `/`, `\\`, `\`)
	return html.UnescapeString(strings.TrimSpace(r.Replace(raw)))
}

// --- Helpers ---

func formatOwner(fullName, username string) string {
	fn := strings.TrimSpace(fullName)
	un := strings.TrimPrefix(strings.TrimSpace(username), "@")
	switch {
	case fn != "" && un != "":
		return fmt.Sprintf("%s (@%s)", fn, un)
	case fn != "":
		return fn
	case un != "":
		return "@" + un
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
