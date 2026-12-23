package bot

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	// ErrUserBusy indicates the user already has a running task.
	ErrUserBusy = errors.New("user already has an active task")
	// ErrServerBusy indicates all global worker slots are currently occupied.
	ErrServerBusy = errors.New("global concurrency limit reached")
)

// CooldownError indicates the user must wait before starting another task.
type CooldownError struct {
	Remaining time.Duration
}

func (e *CooldownError) Error() string {
	secs := int(e.Remaining.Seconds())
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("user in cooldown (%ds remaining)", secs)
}

// Limiter enforces global concurrency, per-user single active task, and per-user cooldown.
type Limiter struct {
	mu          sync.Mutex
	maxGlobal   int
	activeTotal int
	cooldown    time.Duration
	now         func() time.Time
	activeUsers map[int64]bool
	lastDone    map[int64]time.Time
}

// NewLimiter creates a Limiter with maxGlobal concurrent tasks and per-user cooldown.
func NewLimiter(maxGlobal int, cooldown time.Duration) *Limiter {
	if maxGlobal <= 0 {
		maxGlobal = 3
	}
	if cooldown < 0 {
		cooldown = 0
	}
	return &Limiter{
		maxGlobal:   maxGlobal,
		cooldown:    cooldown,
		now:         time.Now,
		activeUsers: make(map[int64]bool),
		lastDone:    make(map[int64]time.Time),
	}
}

// Update hot-reloads the global concurrency limit and per-user cooldown
// without interrupting currently running tasks.
func (l *Limiter) Update(maxGlobal int, cooldown time.Duration) {
	if maxGlobal < 1 {
		maxGlobal = 1
	}
	if cooldown < 0 {
		cooldown = 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.maxGlobal = maxGlobal
	l.cooldown = cooldown
}

// ActiveCount returns the number of currently running tasks.
func (l *Limiter) ActiveCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.activeTotal
}

// Acquire tries to reserve a task slot for userID.
// The returned release function MUST be called once when the task completes.
func (l *Limiter) Acquire(userID int64) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.activeUsers[userID] {
		return nil, ErrUserBusy
	}

	now := l.now()
	if l.cooldown > 0 {
		if last, ok := l.lastDone[userID]; ok {
			elapsed := now.Sub(last)
			if elapsed < l.cooldown {
				return nil, &CooldownError{Remaining: l.cooldown - elapsed}
			}
		}
	}

	if l.activeTotal >= l.maxGlobal {
		return nil, ErrServerBusy
	}

	l.activeUsers[userID] = true
	l.activeTotal++

	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			delete(l.activeUsers, userID)
			if l.activeTotal > 0 {
				l.activeTotal--
			}
			l.lastDone[userID] = l.now()
		})
	}, nil
}
