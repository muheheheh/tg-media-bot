package extractor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
)

var (
	// ErrUnsupportedLink indicates the URL does not match any supported platform or points to an unsupported resource type.
	ErrUnsupportedLink = errors.New("unsupported link")
	// ErrNotFound indicates the referenced post could not be found or is inaccessible.
	ErrNotFound = errors.New("post not found")
	// ErrEmptyMedia indicates the parsed post contains no downloadable media items.
	ErrEmptyMedia = errors.New("post has no media")
	// ErrParseFailed indicates the platform response could not be parsed.
	ErrParseFailed = errors.New("failed to parse post")
)

// UnsupportedLinkError wraps ErrUnsupportedLink with structured platform and kind metadata.
type UnsupportedLinkError struct {
	Platform string
	Kind     string
}

func (e *UnsupportedLinkError) Error() string {
	if e.Platform != "" && e.Kind != "" {
		return fmt.Sprintf("unsupported %s %s link", e.Platform, e.Kind)
	}
	if e.Kind != "" {
		return fmt.Sprintf("unsupported %s link", e.Kind)
	}
	return ErrUnsupportedLink.Error()
}

func (e *UnsupportedLinkError) Unwrap() error { return ErrUnsupportedLink }

// MediaType distinguishes photos and videos inside a Post.
type MediaType string

const (
	MediaTypeImage MediaType = "image"
	MediaTypeVideo MediaType = "video"
)

// Ref uniquely identifies a post on a specific platform.
type Ref struct {
	Platform string
	PostID   string
	RawURL   string
}

// CacheKey returns the canonical "<platform>:<postID>" key for caching and callbacks.
func (r Ref) CacheKey() string {
	if r.Platform == "" || r.PostID == "" {
		return ""
	}
	return r.Platform + ":" + r.PostID
}

// MediaItem describes one downloadable image or video (including Live Photo clips).
type MediaItem struct {
	Type       MediaType
	URLs       []string
	CoverURLs  []string
	Headers    map[string]string
	Width      int
	Height     int
	DurationMs int
	IsLive     bool
}

// AudioInfo describes downloadable background music or standalone audio for a post.
type AudioInfo struct {
	Title   string
	Author  string
	URLs    []string
	Headers map[string]string
}

// Post represents a platform-agnostic extracted post containing media and metadata.
type Post struct {
	Platform     string
	PostID       string
	Author       string
	Desc         string
	CanonicalURL string
	Headers      map[string]string
	Items        []MediaItem
	Audio        *AudioInfo
}

// ItemHeaders merges post-level default headers with item-specific headers.
func (p *Post) ItemHeaders(item MediaItem) map[string]string {
	return mergeHeaders(p.Headers, item.Headers)
}

// AudioHeaders merges post-level default headers with audio-specific headers.
func (p *Post) AudioHeaders() map[string]string {
	if p == nil {
		return nil
	}
	if p.Audio == nil {
		return CloneHeaders(p.Headers)
	}
	return mergeHeaders(p.Headers, p.Audio.Headers)
}

// CloneHeaders returns a shallow copy of a header map.
func CloneHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}

func mergeHeaders(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(override))
	maps.Copy(out, base)
	maps.Copy(out, override)
	return out
}

// Extractor defines the contract for a single platform media extractor.
type Extractor interface {
	// Name returns the unique lowercase platform identifier (e.g. "douyin", "instagram").
	Name() string
	// DisplayName returns the human-readable platform name (e.g. "Douyin", "Instagram").
	DisplayName() string
	// Match checks whether input text contains a URL handled by this extractor.
	Match(text string) (rawURL string, ok bool)
	// Resolve turns input text or URL into a canonical Ref (resolving short links if needed).
	Resolve(ctx context.Context, input string) (Ref, error)
	// Extract fetches the Post metadata and downloadable media URLs by postID.
	Extract(ctx context.Context, postID string) (*Post, error)
}

// Registry holds registered platform extractors in match priority order.
type Registry struct {
	extractors []Extractor
	byName     map[string]Extractor
}

// NewRegistry creates a Registry pre-populated with the given extractors.
func NewRegistry(extractors ...Extractor) *Registry {
	r := &Registry{
		byName: make(map[string]Extractor, len(extractors)),
	}
	for _, ext := range extractors {
		r.Register(ext)
	}
	return r
}

// Register adds an extractor to the registry. Duplicate names replace the existing entry in place.
func (r *Registry) Register(ext Extractor) {
	if ext == nil {
		return
	}
	name := strings.ToLower(strings.TrimSpace(ext.Name()))
	if name == "" {
		return
	}
	if _, exists := r.byName[name]; exists {
		for i, cur := range r.extractors {
			if strings.EqualFold(cur.Name(), name) {
				r.extractors[i] = ext
				break
			}
		}
	} else {
		r.extractors = append(r.extractors, ext)
	}
	r.byName[name] = ext
}

// Get looks up an extractor by platform name.
func (r *Registry) Get(platform string) (Extractor, bool) {
	if r == nil {
		return nil, false
	}
	ext, ok := r.byName[strings.ToLower(strings.TrimSpace(platform))]
	return ext, ok
}

// List returns registered extractors in registration order.
func (r *Registry) List() []Extractor {
	if r == nil || len(r.extractors) == 0 {
		return nil
	}
	out := make([]Extractor, len(r.extractors))
	copy(out, r.extractors)
	return out
}

// Match returns the first registered extractor whose Match succeeds for text.
func (r *Registry) Match(text string) (Extractor, string, bool) {
	if r == nil {
		return nil, "", false
	}
	for _, ext := range r.extractors {
		if rawURL, ok := ext.Match(text); ok {
			return ext, rawURL, true
		}
	}
	return nil, "", false
}

// Resolve finds the matching extractor and resolves input into a Ref.
func (r *Registry) Resolve(ctx context.Context, input string) (Extractor, Ref, error) {
	ext, _, ok := r.Match(input)
	if !ok {
		return nil, Ref{}, ErrUnsupportedLink
	}
	ref, err := ext.Resolve(ctx, input)
	if err != nil {
		return ext, Ref{}, err
	}
	return ext, ref, nil
}

// Extract matches, resolves, and extracts a Post from input text or URL.
func (r *Registry) Extract(ctx context.Context, input string) (*Post, error) {
	ext, ref, err := r.Resolve(ctx, input)
	if err != nil {
		return nil, err
	}
	return ext.Extract(ctx, ref.PostID)
}

// ExtractByID extracts a Post directly using a known platform name and postID.
func (r *Registry) ExtractByID(ctx context.Context, platform, postID string) (*Post, error) {
	ext, ok := r.Get(platform)
	if !ok {
		return nil, ErrUnsupportedLink
	}
	return ext.Extract(ctx, postID)
}
