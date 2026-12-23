package bot

import (
	"container/list"
	"sync"
	"time"

	"github.com/muheheheh/tg-media-bot/internal/extractor"
)

const (
	DefaultCacheCapacity = 200
	DefaultCacheTTL      = 6 * time.Hour
)

// CachedMediaKind identifies how a cached Telegram media item should be resent.
type CachedMediaKind string

const (
	CachedKindPhoto    CachedMediaKind = "photo"
	CachedKindVideo    CachedMediaKind = "video"
	CachedKindDocument CachedMediaKind = "document"
)

// CachedMediaRef stores a Telegram media reference for instant re-sending.
type CachedMediaRef struct {
	Kind          CachedMediaKind
	ID            int64
	AccessHash    int64
	FileReference []byte
}

// CachedPost stores the metadata and Telegram media refs of an extracted post.
type CachedPost struct {
	Platform     string
	PostID       string
	Author       string
	Desc         string
	Caption      string
	CanonicalURL string
	Audio        *extractor.AudioInfo
	Items        []CachedMediaRef
}

// CacheKey builds the canonical "<platform>:<postID>" cache key.
func CacheKey(platform, postID string) string {
	if platform == "" || postID == "" {
		return ""
	}
	return platform + ":" + postID
}

type cacheEntry struct {
	key       string
	value     *CachedPost
	expiresAt time.Time
}

// Cache is a thread-safe LRU cache with TTL for "<platform>:<postID>" -> CachedPost.
type Cache struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	ll       *list.List
	items    map[string]*list.Element
}

// NewCache creates a bounded LRU+TTL cache.
func NewCache(capacity int, ttl time.Duration) *Cache {
	if capacity <= 0 {
		capacity = DefaultCacheCapacity
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return &Cache{
		capacity: capacity,
		ttl:      ttl,
		now:      time.Now,
		ll:       list.New(),
		items:    make(map[string]*list.Element, capacity),
	}
}

// Get retrieves a non-expired CachedPost and marks it as most recently used.
func (c *Cache) Get(key string) (*CachedPost, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.items[key]
	if !ok {
		return nil, false
	}
	entry := elem.Value.(*cacheEntry)
	if !c.now().Before(entry.expiresAt) {
		c.ll.Remove(elem)
		delete(c.items, key)
		return nil, false
	}
	c.ll.MoveToFront(elem)
	return cloneCachedPost(entry.value), true
}

// Set inserts or updates a CachedPost, evicting the least recently used entry if full.
func (c *Cache) Set(key string, post *CachedPost) {
	if key == "" || post == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	exp := c.now().Add(c.ttl)
	if elem, ok := c.items[key]; ok {
		entry := elem.Value.(*cacheEntry)
		entry.value = cloneCachedPost(post)
		entry.expiresAt = exp
		c.ll.MoveToFront(elem)
		return
	}

	if c.ll.Len() >= c.capacity {
		oldest := c.ll.Back()
		if oldest != nil {
			oldEntry := oldest.Value.(*cacheEntry)
			delete(c.items, oldEntry.key)
			c.ll.Remove(oldest)
		}
	}

	elem := c.ll.PushFront(&cacheEntry{
		key:       key,
		value:     cloneCachedPost(post),
		expiresAt: exp,
	})
	c.items[key] = elem
}

// Delete removes a cached entry (for example when Telegram rejects a stale file reference).
func (c *Cache) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.items[key]; ok {
		c.ll.Remove(elem)
		delete(c.items, key)
	}
}

// Len returns the number of entries currently stored.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

func cloneCachedPost(p *CachedPost) *CachedPost {
	if p == nil {
		return nil
	}
	cp := *p
	if len(p.Items) > 0 {
		cp.Items = make([]CachedMediaRef, len(p.Items))
		for i, it := range p.Items {
			cp.Items[i] = it
			if len(it.FileReference) > 0 {
				cp.Items[i].FileReference = append([]byte(nil), it.FileReference...)
			}
		}
	}
	if p.Audio != nil {
		a := *p.Audio
		a.URLs = append([]string(nil), p.Audio.URLs...)
		a.Headers = extractor.CloneHeaders(p.Audio.Headers)
		cp.Audio = &a
	}
	return &cp
}
