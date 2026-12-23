package bot

import (
	"context"
	"sync"
	"time"
)

const DefaultProgressInterval = 2 * time.Second

// ProgressEditor edits or sends a progress message.
type ProgressEditor func(ctx context.Context, text string) error

// ProgressTracker throttles progress updates to at most once per interval (>= 2s),
// skipping duplicate messages while always allowing the initial or forced update.
type ProgressTracker struct {
	mu       sync.Mutex
	interval time.Duration
	now      func() time.Time
	lastSent time.Time
	lastText string
	sentAny  bool
	editor   ProgressEditor
}

// NewProgressTracker creates a throttled progress reporter.
func NewProgressTracker(interval time.Duration, editor ProgressEditor) *ProgressTracker {
	if interval <= 0 {
		interval = DefaultProgressInterval
	}
	return &ProgressTracker{
		interval: interval,
		now:      time.Now,
		editor:   editor,
	}
}

// Update sends text if it differs from the previous text and the throttle interval has elapsed.
func (p *ProgressTracker) Update(ctx context.Context, text string) bool {
	return p.update(ctx, text, false)
}

// Force sends text immediately (bypassing the throttle window) if it differs from the last text.
func (p *ProgressTracker) Force(ctx context.Context, text string) bool {
	return p.update(ctx, text, true)
}

func (p *ProgressTracker) update(ctx context.Context, text string, force bool) bool {
	if p == nil || p.editor == nil || text == "" {
		return false
	}
	p.mu.Lock()
	now := p.now()
	if text == p.lastText {
		p.mu.Unlock()
		return false
	}
	if p.sentAny && !force && now.Sub(p.lastSent) < p.interval {
		p.mu.Unlock()
		return false
	}
	p.lastText = text
	p.lastSent = now
	p.sentAny = true
	p.mu.Unlock()

	return p.editor(ctx, text) == nil
}
