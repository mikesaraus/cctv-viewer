// Package reach probes each camera's port with a plain TCP connect (no
// login), so the page can show offline cameras without opening a stream.
package reach

import (
	"context"
	"errors"
	"maps"
	"net"
	"sync"
	"syscall"
	"time"
)

// Dial matches (*net.Dialer).DialContext.
type Dial func(ctx context.Context, network, addr string) (net.Conn, error)

// Monitor holds the latest probe result per camera.
type Monitor struct {
	every   time.Duration
	timeout time.Duration
	dial    Dial
	// Retry (optional, set before Run) probes the cameras that are not
	// online again this often, between the rounds: a sleeping V380 woken in
	// its phone app stays awake only about 90 s.
	Retry time.Duration

	mu      sync.Mutex
	targets map[string]string // camera id -> host:port
	state   map[string]string
	kick    chan struct{} // SetTargets asks Run for a probe round now
}

// New returns a Monitor for targets (camera id -> "host:port"). Run probes
// every target every `every`, each connect limited to timeout.
func New(targets map[string]string, every, timeout time.Duration, dial func(ctx context.Context, network, addr string) (net.Conn, error)) *Monitor {
	return &Monitor{targets: targets, every: every, timeout: timeout, dial: dial, state: map[string]string{}, kick: make(chan struct{}, 1)}
}

// Run probes all targets at once, then every m.every (and the ones not
// online every m.Retry), until ctx is done.
func (m *Monitor) Run(ctx context.Context) {
	t := time.NewTicker(m.every)
	defer t.Stop()
	var retry <-chan time.Time
	if m.Retry > 0 {
		r := time.NewTicker(m.Retry)
		defer r.Stop()
		retry = r.C
	}
	all := true
	for {
		m.probe(ctx, all)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			all = true
		case <-m.kick:
			all = true
		case <-retry:
			all = false
		}
	}
}

// Get returns "online", "refused" (port closed: for a V380 often the phone
// app holding the camera), "offline" (no answer) or "unknown" (not probed yet,
// or not a camera).
func (m *Monitor) Get(camera string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.state[camera]; ok {
		return s
	}
	return "unknown"
}

// SetTargets replaces the targets (camera id -> "host:port"), forgets the
// state of cameras that are gone and asks Run for a probe round now, so a new
// camera is not "unknown" until the next tick.
func (m *Monitor) SetTargets(t map[string]string) {
	m.mu.Lock()
	m.targets = t
	for id := range m.state {
		if _, ok := t[id]; !ok {
			delete(m.state, id)
		}
	}
	m.mu.Unlock()
	select {
	case m.kick <- struct{}{}:
	default: // one is already pending
	}
}

// probe probes every target, or (all false) those not online.
func (m *Monitor) probe(ctx context.Context, all bool) {
	m.mu.Lock()
	targets := maps.Clone(m.targets)
	if !all {
		maps.DeleteFunc(targets, func(id, _ string) bool { return m.state[id] == "online" })
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for id, addr := range targets {
		wg.Go(func() {
			s := m.connect(ctx, addr)
			if ctx.Err() != nil {
				return // shutting down: a cancelled dial says nothing about the camera
			}
			m.mu.Lock()
			if m.targets[id] == addr { // not removed or moved while probing
				m.state[id] = s
			}
			m.mu.Unlock()
		})
	}
	wg.Wait()
}

func (m *Monitor) connect(ctx context.Context, addr string) string {
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	c, err := m.dial(ctx, "tcp", addr)
	if err == nil {
		if c != nil {
			c.Close()
		}
		return "online"
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "refused"
	}
	return "offline"
}
