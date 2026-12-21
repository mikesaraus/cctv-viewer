package hub

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"cctv-viewer/internal/budget"
)

// fakeClock is a manual clock with timers, so grace expiry is deterministic.
type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []*fakeTimer
}
type fakeTimer struct {
	when    time.Time
	f       func()
	stopped bool
	fired   bool
}

func newClock() *fakeClock { return &fakeClock{t: time.Unix(1000, 0)} }
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ft := &fakeTimer{when: c.t.Add(d), f: f}
	c.timers = append(c.timers, ft)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !ft.stopped && !ft.fired
		ft.stopped = true
		return was
	}
}

// Advance moves time forward, firing due timers in order (callbacks may re-arm).
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.t.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeTimer
		for _, ft := range c.timers {
			if ft.stopped || ft.fired || ft.when.After(target) {
				continue
			}
			if next == nil || ft.when.Before(next.when) {
				next = ft
			}
		}
		if next == nil {
			c.t = target
			c.mu.Unlock()
			return
		}
		next.fired = true
		if next.when.After(c.t) {
			c.t = next.when
		}
		c.mu.Unlock()
		next.f()
	}
}

type fakeHolder struct {
	mu      sync.Mutex
	starts  map[string]int
	running map[string]int
	err     error // if set, hold fails at once with it
	started chan string
}

func newHolder() *fakeHolder {
	return &fakeHolder{starts: map[string]int{}, running: map[string]int{}, started: make(chan string, 64)}
}
func (f *fakeHolder) hold(ctx context.Context, stream string) error {
	f.mu.Lock()
	f.starts[stream]++
	f.running[stream]++
	herr := f.err
	f.mu.Unlock()
	f.started <- stream
	if herr != nil { // upstream failed at once
		f.mu.Lock()
		f.running[stream]--
		f.mu.Unlock()
		return herr
	}
	<-ctx.Done()
	f.mu.Lock()
	f.running[stream]--
	f.mu.Unlock()
	return ctx.Err()
}
func (f *fakeHolder) get(m map[string]int, s string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return m[s]
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

// waitStarted waits until the holder goroutine for a stream is running.
func (f *fakeHolder) waitRunning(t *testing.T, s string, n int) {
	t.Helper()
	eventually(t, "holder running", func() bool { return f.get(f.running, s) == n })
}

type env struct {
	c *fakeClock
	b *budget.Budget
	f *fakeHolder
	h *Hub
}

func setup() *env {
	c := newClock()
	b := budget.New(20*time.Second, 10*time.Minute, 6, c.Now)
	f := newHolder()
	h := NewWithTimer(b, f.hold, 60*time.Second, c.Now, c.AfterFunc)
	return &env{c, b, f, h}
}

func (e *env) acquire(t *testing.T, stream, cam string) func() {
	t.Helper()
	rel, err := e.h.Acquire(stream, cam, func() {})
	if err != nil {
		t.Fatalf("Acquire(%s): %v", stream, err)
	}
	return func() { rel(true) }
}

func TestFirstAcquireTakesBudgetSecondDoesNot(t *testing.T) {
	e := setup()
	r1 := e.acquire(t, "tc70", "tc70")
	// budget now used: a Take right away must be refused by the gap
	if w := e.b.Peek("tc70"); w != 20*time.Second {
		t.Fatalf("Peek = %v, want 20s (one Take recorded)", w)
	}
	r2 := e.acquire(t, "tc70", "tc70") // no error even though budget is gapped
	if w := e.b.Peek("tc70"); w != 20*time.Second {
		t.Fatalf("second Acquire took budget: Peek = %v", w)
	}
	r1()
	r2()
}

func TestFlickingReusesHolder(t *testing.T) {
	e := setup()
	r := e.acquire(t, "tc70", "tc70")
	r()
	e.f.waitRunning(t, "tc70", 1)

	e.c.Advance(10 * time.Second)
	r = e.acquire(t, "tc70", "tc70")
	if w := e.b.Peek("tc70"); w != 10*time.Second {
		t.Fatalf("flick took budget: Peek = %v, want 10s left of the gap", w)
	}
	if e.f.get(e.f.starts, "tc70") != 1 || !e.h.holding("tc70") {
		t.Fatal("holder should still be the single running one")
	}
	r()
	e.c.Advance(59 * time.Second)
	if !e.h.holding("tc70") {
		t.Fatal("holder stopped before grace")
	}
	e.c.Advance(2 * time.Second)
	if e.h.holding("tc70") {
		t.Fatal("holder still held after grace")
	}
	e.f.waitRunning(t, "tc70", 0)
	if e.f.get(e.f.starts, "tc70") != 1 {
		t.Fatal("holder restarted")
	}
}

func TestReleaseWhileHoldingExtendsDeadline(t *testing.T) {
	e := setup()
	r := e.acquire(t, "tc70", "tc70")
	r() // holder starts at t0, deadline t0+60
	e.f.waitRunning(t, "tc70", 1)
	e.c.Advance(50 * time.Second)
	r = e.acquire(t, "tc70", "tc70")
	r()                           // deadline -> t0+110
	e.c.Advance(59 * time.Second) // t0+109
	if !e.h.holding("tc70") {
		t.Fatal("holder stopped at +109s")
	}
	e.c.Advance(2 * time.Second) // t0+111
	if e.h.holding("tc70") {
		t.Fatal("holder still held at +111s")
	}
	e.f.waitRunning(t, "tc70", 0)
	if n := e.f.get(e.f.starts, "tc70"); n != 1 {
		t.Fatalf("holder started %d times, want 1", n)
	}
}

func TestHolderNotStoppedWhileSessionActive(t *testing.T) {
	e := setup()
	r := e.acquire(t, "tc70", "tc70")
	r()
	e.f.waitRunning(t, "tc70", 1)
	r = e.acquire(t, "tc70", "tc70")
	e.c.Advance(120 * time.Second) // timer fires while a viewer is active
	if !e.h.holding("tc70") {
		t.Fatal("holder stopped under an active session")
	}
	r() // grace restarts from release
	e.c.Advance(59 * time.Second)
	if !e.h.holding("tc70") {
		t.Fatal("holder stopped before new grace")
	}
	e.c.Advance(2 * time.Second)
	if e.h.holding("tc70") {
		t.Fatal("holder still held after new grace")
	}
	e.f.waitRunning(t, "tc70", 0)
}

func TestWaitErrorWhenOverBudget(t *testing.T) {
	e := setup()
	r, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatal(err)
	}
	r(false)
	e.c.Advance(1 * time.Second)
	_, err = e.h.Acquire("tc70", "tc70", func() {})
	var we *WaitError
	if !errors.As(err, &we) {
		t.Fatalf("err = %v, want *WaitError", err)
	}
	if we.RetryAfter != 19*time.Second {
		t.Fatalf("RetryAfter = %v, want 19s", we.RetryAfter)
	}
}

func TestBlockCancelsSessionsAndRefuses(t *testing.T) {
	e := setup()
	var mu sync.Mutex
	cancelled := map[string]int{}
	mk := func(s string) func() {
		return func() { mu.Lock(); cancelled[s]++; mu.Unlock() }
	}
	r1, err := e.h.Acquire("tc70", "tc70", mk("tc70"))
	if err != nil {
		t.Fatal(err)
	}
	r2, err := e.h.Acquire("cam-b", "tc70", mk("cam-b"))
	if err != nil {
		t.Fatal(err)
	}
	// a holder for another camera must survive
	ro := e.acquire(t, "other", "other")
	ro()
	e.f.waitRunning(t, "other", 1)
	// a holder for the same camera on a third stream
	rs := e.acquire(t, "tc70-sd", "tc70")
	rs()
	e.f.waitRunning(t, "tc70-sd", 1)

	e.h.Block("tc70", 10*time.Minute)
	mu.Lock()
	if cancelled["tc70"] != 1 || cancelled["cam-b"] != 1 {
		t.Fatalf("live session not cancelled: %v", cancelled)
	}
	mu.Unlock()
	e.h.Block("tc70", 10*time.Minute) // twice: sessions are cancelled once
	mu.Lock()
	if cancelled["tc70"] != 1 || cancelled["cam-b"] != 1 {
		t.Fatalf("second Block re-cancelled: %v", cancelled)
	}
	mu.Unlock()
	if e.h.holding("tc70-sd") {
		t.Fatal("blocked camera's holder still held")
	}
	e.f.waitRunning(t, "tc70-sd", 0)
	if e.f.get(e.f.running, "other") != 1 {
		t.Fatal("block stopped another camera's holder")
	}
	r1(true)
	r2(true) // late release after block must not start a holder
	if e.h.holding("cam-b") {
		t.Fatal("holder started for blocked camera")
	}

	_, err = e.h.Acquire("tc70", "tc70", func() {})
	var be *BlockedError
	if !errors.As(err, &be) {
		t.Fatalf("err = %v, want *BlockedError", err)
	}
	if !be.Until.Equal(e.c.Now().Add(10 * time.Minute)) {
		t.Fatalf("Until = %v", be.Until)
	}
	if st := e.h.State("tc70", []string{"tc70", "cam-b"}); !st.Rejected {
		t.Fatal("State.Rejected should be true during block")
	}
	e.c.Advance(10*time.Minute + time.Second)
	if st := e.h.State("tc70", []string{"tc70"}); st.Rejected {
		t.Fatal("State.Rejected after block expiry")
	}
	rel, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatalf("Acquire after block: %v", err)
	}
	rel(true)
}

func TestStateWait(t *testing.T) {
	e := setup()
	r := e.acquire(t, "tc70", "tc70")
	if st := e.h.State("tc70", []string{"tc70"}); st.Wait != 0 || st.Rejected {
		t.Fatalf("warm stream: %+v", st)
	}
	r()
	e.f.waitRunning(t, "tc70", 1)
	if st := e.h.State("tc70", []string{"tc70"}); st.Wait != 0 {
		t.Fatalf("held stream: %+v", st)
	}
	if st := e.h.State("tc70", []string{"tc70", "cam-b"}); st.Wait != 0 {
		t.Fatalf("untouched stream waits: %+v", st)
	}
}

func TestConcurrentAcquireRelease(t *testing.T) {
	c := newClock()
	b := budget.New(0, time.Hour, 1<<30, c.Now)
	f := newHolder()
	h := NewWithTimer(b, f.hold, time.Minute, c.Now, c.AfterFunc)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				rel, err := h.Acquire("s", "cam", func() {})
				if err == nil {
					rel(true)
					rel(false) // idempotent
				}
				if j%10 == 0 {
					h.State("cam", []string{"s"})
				}
			}
		}()
	}
	wg.Wait()
	h.Block("cam", time.Minute)
	eventually(t, "holders stopped", func() bool { return f.get(f.running, "s") == 0 })
}

func TestUnhealthyReleaseStartsNoHolder(t *testing.T) {
	e := setup()
	r, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatal(err)
	}
	r(false)
	if e.h.holding("tc70") || e.f.get(e.f.starts, "tc70") != 0 {
		t.Fatal("unhealthy release started a holder")
	}
	// the next Acquire is cold and takes budget (gap not yet over)
	e.c.Advance(5 * time.Second)
	_, err = e.h.Acquire("tc70", "tc70", func() {})
	var we *WaitError
	if !errors.As(err, &we) || we.RetryAfter != 15*time.Second {
		t.Fatalf("err = %v, want WaitError 15s", err)
	}
	e.c.Advance(15 * time.Second)
	if r, err = e.h.Acquire("tc70", "tc70", func() {}); err != nil {
		t.Fatalf("Acquire after gap: %v", err)
	}
	r(true)
}

func TestUnhealthyReleaseKeepsRunningHolderExpiring(t *testing.T) {
	e := setup()
	r := e.acquire(t, "tc70", "tc70")
	r()
	e.f.waitRunning(t, "tc70", 1)
	r2, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatal(err)
	}
	e.c.Advance(90 * time.Second) // timer fires under a live session
	r2(false)                     // deadline already past: holder must still expire
	e.c.Advance(time.Second)
	if e.h.holding("tc70") {
		t.Fatal("holder leaked after unhealthy release")
	}
}

func TestHolderErrorLogged(t *testing.T) {
	e := setup()
	var mu sync.Mutex
	var logs []string
	e.h.Logf = func(f string, a ...any) { mu.Lock(); logs = append(logs, fmt.Sprintf(f, a...)); mu.Unlock() }
	e.f.err = errors.New("dial failed")
	r := e.acquire(t, "tc70", "tc70")
	r()
	eventually(t, "log line", func() bool { mu.Lock(); defer mu.Unlock(); return len(logs) == 1 })
	if logs[0] != "holder tc70 ended: dial failed" {
		t.Fatalf("log = %q", logs[0])
	}
	// a normal stop (ctx cancelled) logs nothing
	e.f.err = nil
	// fresh stream: tc70 is still inside its 20 s login gap
	r = e.acquire(t, "tc71", "tc71")
	r()
	e.f.waitRunning(t, "tc71", 1)
	e.c.Advance(61 * time.Second)
	e.f.waitRunning(t, "tc71", 0)
	mu.Lock()
	defer mu.Unlock()
	if len(logs) != 1 {
		t.Fatalf("unexpected logs: %v", logs)
	}
}

func TestBlockBoundary(t *testing.T) {
	e := setup()
	e.h.Block("tc70", 10*time.Minute)
	e.c.Advance(10*time.Minute - time.Nanosecond)
	if !e.h.State("tc70", nil).Rejected {
		t.Fatal("allowed 1ns before the block ends")
	}
	if _, err := e.h.Acquire("tc70", "tc70", func() {}); err == nil {
		t.Fatal("Acquire allowed 1ns before the block ends")
	}
	e.c.Advance(time.Nanosecond)
	if e.h.State("tc70", nil).Rejected {
		t.Fatal("still blocked at exactly 10m")
	}
	if rel, err := e.h.Acquire("tc70", "tc70", func() {}); err != nil {
		t.Fatalf("Acquire at exactly 10m: %v", err)
	} else {
		rel(true)
	}
}

func TestStateWaitColdStreamInsideGap(t *testing.T) {
	e := setup()
	r, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatal(err)
	}
	r(false) // cold again, inside the 20 s gap
	e.c.Advance(5 * time.Second)
	if st := e.h.State("tc70", []string{"tc70"}); st.Wait != 15*time.Second || st.Rejected {
		t.Fatalf("State = %+v, want Wait 15s", st)
	}
}

func TestEarlyEndingHolderClearsState(t *testing.T) {
	e := setup()
	e.f.err = errors.New("upstream gone") // holder returns at once
	r := e.acquire(t, "tc70", "tc70")
	r() // healthy release starts a holder that dies immediately
	eventually(t, "holder state cleared", func() bool { return !e.h.holding("tc70") })
	e.c.Advance(time.Second)
	_, err := e.h.Acquire("tc70", "tc70", func() {})
	var we *WaitError
	if !errors.As(err, &we) || we.RetryAfter != 19*time.Second {
		t.Fatalf("err = %v, want WaitError 19s (cold Acquire must take budget)", err)
	}
}

// Ruling R24: go2rtc's producer for the stream failed. Drop ends the stream's
// sessions and holder without blocking the camera, so go2rtc's own reconnects
// stop and viewers come back through the budget.
func TestDropCancelsSessionsAndStopsHolder(t *testing.T) {
	e := setup()
	var mu sync.Mutex
	cancelled := map[string]int{}
	mk := func(s string) func() {
		return func() { mu.Lock(); cancelled[s]++; mu.Unlock() }
	}
	first := e.acquire(t, "tc70", "tc70") // takes the budget at t0
	first()
	e.f.waitRunning(t, "tc70", 1) // grace holder running
	r1, err := e.h.Acquire("tc70", "tc70", mk("a"))
	if err != nil {
		t.Fatal(err)
	}
	r2, err := e.h.Acquire("tc70", "tc70", mk("b"))
	if err != nil {
		t.Fatal(err)
	}
	// another stream of another camera: session and holder must survive
	ro := e.acquire(t, "other", "other")
	ro()
	e.f.waitRunning(t, "other", 1)
	rOther, err := e.h.Acquire("other", "other", mk("other"))
	if err != nil {
		t.Fatal(err)
	}

	e.c.Advance(5 * time.Second)
	peek := e.b.Peek("tc70")
	e.h.Drop("tc70")
	mu.Lock()
	if cancelled["a"] != 1 || cancelled["b"] != 1 || cancelled["other"] != 0 {
		t.Fatalf("cancelled = %v", cancelled)
	}
	mu.Unlock()
	if e.h.holding("tc70") {
		t.Fatal("holder still held after Drop")
	}
	e.f.waitRunning(t, "tc70", 0)
	if !e.h.holding("other") || e.f.get(e.f.running, "other") != 1 {
		t.Fatal("Drop stopped another stream's holder")
	}
	if st := e.h.State("tc70", []string{"tc70"}); st.Rejected {
		t.Fatal("Drop blocked the camera")
	}
	if got := e.b.Peek("tc70"); got != peek {
		t.Fatalf("Drop changed the budget: Peek %v -> %v", peek, got)
	}

	e.h.Drop("tc70") // again: nothing left to cancel
	mu.Lock()
	if cancelled["a"] != 1 || cancelled["b"] != 1 {
		t.Fatalf("second Drop re-cancelled: %v", cancelled)
	}
	mu.Unlock()

	// The dropped sessions' own releases come late and change nothing, even
	// a healthy one: no holder (the source failed).
	r1(true)
	r2(false)
	if e.h.holding("tc70") || e.f.get(e.f.starts, "tc70") != 1 {
		t.Fatal("a dropped session's release started a holder")
	}

	// The stream is cold: the next Acquire is governed by the budget only.
	_, err = e.h.Acquire("tc70", "tc70", func() {})
	var we *WaitError
	if !errors.As(err, &we) || we.RetryAfter != 15*time.Second {
		t.Fatalf("err = %v, want WaitError 15s", err)
	}
	if st := e.h.State("tc70", []string{"tc70"}); st.Wait != 15*time.Second {
		t.Fatalf("State.Wait = %v, want 15s", st.Wait)
	}
	e.c.Advance(15 * time.Second)
	r3, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatalf("Acquire after the gap: %v", err)
	}
	if w := e.b.Peek("tc70"); w != 20*time.Second {
		t.Fatalf("Peek = %v, want 20s (the new Acquire was charged)", w)
	}
	rOther(true)
	r3(true)
	e.f.waitRunning(t, "tc70", 1) // a healthy release after Drop holds again
}

func TestDropLateReleaseDoesNotTouchNewSessions(t *testing.T) {
	e := setup()
	old, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatal(err)
	}
	e.h.Drop("tc70")
	e.c.Advance(20 * time.Second)
	r1, err := e.h.Acquire("tc70", "tc70", func() {}) // charged
	if err != nil {
		t.Fatal(err)
	}
	old(true) // late release of the dropped session
	// r1 is still live, so a second viewer joins without a login
	r2, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatalf("second viewer of a live stream: %v", err)
	}
	r2(true)
	if e.h.holding("tc70") {
		t.Fatal("holder started while r1 is live")
	}
	r1(true)
	e.f.waitRunning(t, "tc70", 1)
}

func TestDropUnknownStream(t *testing.T) {
	e := setup()
	e.h.Drop("nothing") // no sessions, no holder: no effect
	if e.h.holding("nothing") || e.f.get(e.f.starts, "nothing") != 0 {
		t.Fatal("Drop of an unknown stream started a holder")
	}
	if st := e.h.State("cam", []string{"nothing"}); st.Rejected || st.Wait != 0 {
		t.Fatalf("State after Drop = %+v, want not rejected, no wait", st)
	}
	// a real stream afterwards is charged by the budget as usual
	r := e.acquire(t, "tc70", "tc70")
	if w := e.b.Peek("tc70"); w != 20*time.Second {
		t.Fatalf("Peek = %v, want 20s (Acquire charged)", w)
	}
	r()
	e.f.waitRunning(t, "tc70", 1)
	if e.h.holding("nothing") {
		t.Fatal("holder for the unknown stream")
	}
}

func TestUnblockClearsBlock(t *testing.T) {
	e := setup()
	e.h.Block("tc70", 10*time.Minute)
	if !e.h.State("tc70", nil).Rejected {
		t.Fatal("not blocked")
	}
	e.h.Unblock("tc70")
	if e.h.State("tc70", nil).Rejected {
		t.Fatal("still blocked after Unblock")
	}
	rel, err := e.h.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatalf("Acquire after Unblock: %v", err)
	}
	rel(true)
}

// --- rest after a disconnect (V380 cameras wedge on a quick re-login) ---

func setupRest() *env {
	e := setup()
	e.h.RestFor = func(stream string) time.Duration {
		if stream == "v380" {
			return 30 * time.Second
		}
		return 0
	}
	return e
}

func wantWait(t *testing.T, e *env, stream string, want time.Duration) {
	t.Helper()
	_, err := e.h.Acquire(stream, stream, func() {})
	var we *WaitError
	if !errors.As(err, &we) || we.RetryAfter != want {
		t.Fatalf("Acquire(%s) = %v, want WaitError %s", stream, err, want)
	}
	if st := e.h.State(stream, []string{stream}); st.Wait != want {
		t.Fatalf("State(%s).Wait = %s, want %s", stream, st.Wait, want)
	}
}

func TestRestAfterHolderExpires(t *testing.T) {
	e := setupRest()
	r := e.acquire(t, "v380", "v380")
	r()
	e.f.waitRunning(t, "v380", 1)
	e.c.Advance(60 * time.Second) // grace ends: holder stops, camera disconnected
	wantWait(t, e, "v380", 30*time.Second)
	e.c.Advance(30 * time.Second)
	e.acquire(t, "v380", "v380")()
}

func TestRestAfterDrop(t *testing.T) {
	e := setupRest()
	e.acquire(t, "v380", "v380")
	e.c.Advance(time.Hour) // the login budget is long free
	e.h.Drop("v380")
	wantWait(t, e, "v380", 30*time.Second)
}

func TestDropOfIdleStreamDoesNotRest(t *testing.T) {
	e := setupRest()
	e.h.Drop("v380") // nothing was connected
	e.acquire(t, "v380", "v380")()
}

func TestRestAfterUpstreamFailure(t *testing.T) {
	e := setupRest()
	rel, err := e.h.Acquire("v380", "v380", func() {})
	if err != nil {
		t.Fatal(err)
	}
	e.c.Advance(time.Hour)
	rel(false) // last viewer, upstream failed, no holder
	wantWait(t, e, "v380", 30*time.Second)
}

func TestRestAfterHolderEndsOnItsOwn(t *testing.T) {
	e := setupRest()
	r := e.acquire(t, "v380", "v380")
	e.c.Advance(time.Hour)
	e.f.err = errors.New("upstream gone")
	r() // holder starts and its upstream ends at once
	eventually(t, "holder gone", func() bool { return !e.h.holding("v380") })
	wantWait(t, e, "v380", 30*time.Second)
}

func TestNoRestWhenRestForIsZero(t *testing.T) {
	e := setupRest()
	e.acquire(t, "tc70", "tc70")
	e.c.Advance(time.Hour)
	e.h.Drop("tc70")
	e.acquire(t, "tc70", "tc70")()
}

func TestRestMarksStreamNow(t *testing.T) {
	e := setupRest()
	e.h.Rest("v380") // gateway start: a previous run may just have disconnected
	wantWait(t, e, "v380", 30*time.Second)
	e.h.Rest("tc70") // RestFor 0: no effect
	e.acquire(t, "tc70", "tc70")()
}
