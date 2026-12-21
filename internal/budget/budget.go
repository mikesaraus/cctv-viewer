// Package budget limits how often a camera stream may be logged in to.
// Tapo cameras lock their login after repeated connections, so every new
// upstream connection must first get a Take.
package budget

import (
	"sync"
	"time"
)

// Budget allows at most max logins per window per stream, and at least minGap
// between two logins of the same stream.
type Budget struct {
	minGap, window time.Duration
	max            int
	now            func() time.Time

	mu    sync.Mutex
	takes map[string][]time.Time
}

func New(minGap, window time.Duration, max int, now func() time.Time) *Budget {
	return &Budget{minGap: minGap, window: window, max: max, now: now, takes: map[string][]time.Time{}}
}

// wait returns how long until a Take would succeed. Caller holds b.mu.
func (b *Budget) wait(stream string) time.Duration {
	now := b.now()
	ts := b.takes[stream]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= b.window {
		i++
	}
	ts = ts[i:]
	b.takes[stream] = ts
	var w time.Duration
	if n := len(ts); n > 0 {
		if g := b.minGap - now.Sub(ts[n-1]); g > w {
			w = g
		}
		if n >= b.max {
			if g := b.window - now.Sub(ts[n-b.max]); g > w {
				w = g
			}
		}
	}
	return w
}

// Take records a login for stream if allowed. When refused it returns how
// long to wait and records nothing.
func (b *Budget) Take(stream string) (retryAfter time.Duration, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if w := b.wait(stream); w > 0 {
		return w, false
	}
	b.takes[stream] = append(b.takes[stream], b.now())
	return 0, true
}

// Peek returns the wait before a Take would succeed, without recording.
func (b *Budget) Peek(stream string) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.wait(stream)
}
