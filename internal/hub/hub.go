// Package hub tracks viewers per stream and keeps a camera's upstream
// connection open for a grace period after the last viewer leaves, so that
// flicking between views or backgrounding a phone does not cost a camera login.
//
// go2rtc closes a camera source ~50 ms after its last consumer leaves, so the
// grace period is provided here by a "holder": an extra consumer started when
// the last viewer releases. The holder is never restarted; later releases only
// extend its deadline.
package hub

import (
	"context"
	"fmt"
	"sync"
	"time"

	"cctv-viewer/internal/budget"
)

// Holder blocks, keeping the stream's upstream open, until ctx is done or the
// upstream ends.
type Holder func(ctx context.Context, stream string) error

// AfterFunc schedules f after d and returns a stop function (like time.AfterFunc).
// It exists so tests can drive timers with a fake clock.
type AfterFunc func(d time.Duration, f func()) (stop func() bool)

// WaitError: the login budget is exhausted; retry later.
type WaitError struct{ RetryAfter time.Duration }

func (e *WaitError) Error() string {
	return fmt.Sprintf("login budget exhausted, retry in %s", e.RetryAfter.Round(time.Second))
}

// BlockedError: the camera rejected our login; no attempts until Until.
type BlockedError struct{ Until time.Time }

func (e *BlockedError) Error() string { return "camera blocked until " + e.Until.Format(time.RFC3339) }

// State is what the UI needs to know about a camera.
type State struct {
	Rejected bool          // camera is blocked after a login rejection
	Wait     time.Duration // longest wait before a cold stream of the camera may log in (remaining block time if Rejected)
}

type session struct {
	camera    string
	stream    string
	cancel    func()
	cancelled bool
}

type holding struct {
	camera   string
	stop     context.CancelFunc
	deadline time.Time
	armed    bool // a timer callback is pending
}

type Hub struct {
	b     *budget.Budget
	hold  Holder
	grace time.Duration
	now   func() time.Time
	after AfterFunc

	// Logf receives diagnostics (holder errors). Default: discard. Set before use.
	Logf func(format string, args ...any)

	// RestFor says how long a stream's camera must rest after its upstream
	// connection ends before the next login (0: no rest). V380 cameras wedge
	// (port closed until a power cycle) when a new login follows a disconnect
	// within seconds, as after a go2rtc restart. nil means no rest. Set before use.
	RestFor func(stream string) time.Duration

	mu      sync.Mutex
	active  map[string]int      // stream -> live sessions
	holders map[string]*holding // stream -> running holder
	blocked map[string]time.Time
	rest    map[string]time.Time // stream -> no login before this time
	live    map[*session]struct{}
}

// New builds a Hub using real timers.
func New(b *budget.Budget, hold Holder, grace time.Duration, now func() time.Time) *Hub {
	return NewWithTimer(b, hold, grace, now, func(d time.Duration, f func()) func() bool {
		return time.AfterFunc(d, f).Stop
	})
}

// NewWithTimer is New with an injectable timer, for tests with a fake clock.
func NewWithTimer(b *budget.Budget, hold Holder, grace time.Duration, now func() time.Time, after AfterFunc) *Hub {
	return &Hub{
		b: b, hold: hold, grace: grace, now: now, after: after,
		Logf:    func(string, ...any) {},
		active:  map[string]int{},
		holders: map[string]*holding{},
		blocked: map[string]time.Time{},
		rest:    map[string]time.Time{},
		live:    map[*session]struct{}{},
	}
}

func (h *Hub) isBlocked(camera string) (time.Time, bool) {
	until, ok := h.blocked[camera]
	if ok && !h.now().Before(until) {
		delete(h.blocked, camera)
		return time.Time{}, false
	}
	return until, ok
}

// Acquire registers a viewer of stream (belonging to camera). cancel is called
// if the camera gets blocked, or the stream dropped (Drop), while the session
// is live. A camera login is charged to the budget only when the stream has no
// viewer and no holder.
//
// release(healthy) ends the session; it is idempotent. Pass healthy=true only
// if the session ended normally with a working upstream: only then is a grace
// holder started or extended. After an upstream failure go2rtc's source is
// already closed, and a holder would dial the camera with an uncharged login.
// After Drop, release is a no-op.
func (h *Hub) Acquire(stream, camera string, cancel func()) (release func(healthy bool), err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if until, ok := h.isBlocked(camera); ok {
		return nil, &BlockedError{Until: until}
	}
	if h.active[stream] == 0 && h.holders[stream] == nil {
		if w := h.restWait(stream); w > 0 {
			return nil, &WaitError{RetryAfter: w}
		}
		if ra, ok := h.b.Take(stream); !ok {
			return nil, &WaitError{RetryAfter: ra}
		}
	}
	s := &session{camera: camera, stream: stream, cancel: cancel}
	h.live[s] = struct{}{}
	h.active[stream]++
	var once sync.Once
	return func(healthy bool) { once.Do(func() { h.release(s, healthy) }) }, nil
}

func (h *Hub) release(s *session, healthy bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.live[s]; !ok {
		return // dropped: no longer counted, and its source failed
	}
	delete(h.live, s)
	h.active[s.stream]--
	if h.active[s.stream] > 0 {
		return
	}
	delete(h.active, s.stream)
	if _, blocked := h.isBlocked(s.camera); blocked {
		return
	}
	hd := h.holders[s.stream]
	if !healthy {
		if hd == nil {
			h.ended(s.stream) // the upstream failed and nothing holds it
		}
		// Keep any running holder on its current deadline, but make sure it
		// still has a timer (it may have fired while this session was live).
		if hd != nil && !hd.armed {
			h.arm(s.stream, hd, max(hd.deadline.Sub(h.now()), 0))
		}
		return
	}
	deadline := h.now().Add(h.grace)
	if hd != nil {
		hd.deadline = deadline // extend, never restart
		if !hd.armed {
			h.arm(s.stream, hd, h.grace)
		}
		return
	}
	h.startHolder(s.stream, s.camera, deadline)
}

// startHolder runs the holder goroutine. Caller holds h.mu.
func (h *Hub) startHolder(stream, camera string, deadline time.Time) {
	ctx, stop := context.WithCancel(context.Background())
	hd := &holding{camera: camera, stop: stop, deadline: deadline}
	h.holders[stream] = hd
	h.arm(stream, hd, h.grace)
	go func() {
		err := h.hold(ctx, stream)
		stopped := ctx.Err() != nil // we asked it to stop; its error is expected
		stop()
		h.mu.Lock()
		// Note: between hold returning and this point (microseconds) the
		// holders entry still exists, so an Acquire in that window sees a
		// holder and skips the budget Take. Accepted: the source was open a
		// moment ago.
		if h.holders[stream] == hd { // ended early: clear holding state
			delete(h.holders, stream)
			if h.active[stream] == 0 {
				h.ended(stream)
			}
		}
		logf := h.Logf
		h.mu.Unlock()
		if err != nil && !stopped {
			logf("holder %s ended: %v", stream, err) // outside the lock
		}
	}()
}

// arm schedules an expiry check. Caller holds h.mu.
func (h *Hub) arm(stream string, hd *holding, d time.Duration) {
	hd.armed = true
	h.after(d, func() { h.expire(stream, hd) })
}

func (h *Hub) expire(stream string, hd *holding) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.holders[stream] != hd {
		return
	}
	hd.armed = false
	if h.active[stream] > 0 {
		return // a viewer is on; the next release sets a fresh deadline
	}
	if rem := hd.deadline.Sub(h.now()); rem > 0 {
		h.arm(stream, hd, rem)
		return
	}
	delete(h.holders, stream)
	hd.stop()
	h.ended(stream)
}

// ended starts the rest of stream's camera after its upstream connection
// ended. Caller holds h.mu.
func (h *Hub) ended(stream string) {
	if h.RestFor == nil {
		return
	}
	d := h.RestFor(stream)
	if d <= 0 {
		return
	}
	if until := h.now().Add(d); until.After(h.rest[stream]) {
		h.rest[stream] = until
	}
}

// restWait is how long stream must still rest. Caller holds h.mu.
func (h *Hub) restWait(stream string) time.Duration {
	until, ok := h.rest[stream]
	if !ok {
		return 0
	}
	if w := until.Sub(h.now()); w > 0 {
		return w
	}
	delete(h.rest, stream)
	return 0
}

// Rest starts stream's rest now, as if its upstream had just ended. Call it
// at startup for streams a previous run may have just disconnected.
func (h *Hub) Rest(stream string) {
	h.mu.Lock()
	h.ended(stream)
	h.mu.Unlock()
}

// Unblock clears the camera's login-rejected block, so the next viewer may
// try the (new) login. It does not touch the login budget.
func (h *Hub) Unblock(camera string) {
	h.mu.Lock()
	delete(h.blocked, camera)
	h.mu.Unlock()
}

// Block refuses the camera for d, cancels its live sessions and stops its holders.
func (h *Hub) Block(camera string, d time.Duration) {
	h.mu.Lock()
	h.blocked[camera] = h.now().Add(d)
	var cancels []func()
	for s := range h.live {
		if s.camera == camera && !s.cancelled {
			s.cancelled = true
			cancels = append(cancels, s.cancel)
		}
	}
	for stream, hd := range h.holders {
		if hd.camera == camera {
			delete(h.holders, stream)
			hd.stop()
		}
	}
	h.mu.Unlock()
	for _, c := range cancels { // outside the lock: cancel may call release
		c()
	}
}

// Drop ends every session of stream and stops its holder, without blocking
// the camera and without touching the budget (ruling R24). If anything was
// connected, the camera's rest (RestFor) starts. It is for a stream
// whose go2rtc source failed: go2rtc would reconnect to the camera on its own
// for as long as any consumer stays attached, outside the login budget.
//
// Each session's cancel is called (once, outside the lock). The dropped
// sessions stop counting as viewers at once, so the next Acquire of the
// stream is cold and charged to the budget; their release is then a no-op,
// which also means no grace holder starts for them.
func (h *Hub) Drop(stream string) {
	h.mu.Lock()
	if h.active[stream] > 0 || h.holders[stream] != nil {
		h.ended(stream) // its upstream is being cut
	}
	var cancels []func()
	for s := range h.live {
		if s.stream != stream {
			continue
		}
		delete(h.live, s)
		if !s.cancelled {
			s.cancelled = true
			cancels = append(cancels, s.cancel)
		}
	}
	delete(h.active, stream)
	if hd := h.holders[stream]; hd != nil {
		delete(h.holders, stream)
		hd.stop()
	}
	h.mu.Unlock()
	for _, c := range cancels { // outside the lock: cancel may call release
		c()
	}
}

// State reports whether the camera is blocked and how long a cold stream would wait.
func (h *Hub) State(camera string, streams []string) State {
	h.mu.Lock()
	defer h.mu.Unlock()
	if until, ok := h.isBlocked(camera); ok {
		return State{Rejected: true, Wait: until.Sub(h.now())}
	}
	var st State
	for _, s := range streams {
		if h.active[s] > 0 || h.holders[s] != nil {
			continue
		}
		if w := max(h.b.Peek(s), h.restWait(s)); w > st.Wait {
			st.Wait = w
		}
	}
	return st
}

// StreamLookup maps a go2rtc stream name to its camera id. The settings page
// swaps the camera list live, so users call it for every request instead of
// holding a map.
type StreamLookup func(stream string) (camera string, ok bool)

// LookupMap returns a StreamLookup over a fixed map.
func LookupMap(m map[string]string) StreamLookup {
	return func(stream string) (string, bool) {
		c, ok := m[stream]
		return c, ok
	}
}
