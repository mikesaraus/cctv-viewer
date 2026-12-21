package reach

import (
	"context"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestReachClassifies(t *testing.T) {
	targets := map[string]string{
		"up":      "10.0.0.1:554",
		"refuses": "10.0.0.2:8800",
		"silent":  "10.0.0.3:554",
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" {
			t.Errorf("network = %q, want tcp", network)
		}
		switch addr {
		case "10.0.0.1:554":
			c1, c2 := net.Pipe()
			c2.Close()
			return c1, nil
		case "10.0.0.2:8800":
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &netSyscallErr{syscall.ECONNREFUSED}}
		default:
			<-ctx.Done() // no answer: the probe's timeout ends it
			return nil, ctx.Err()
		}
	}
	m := New(targets, time.Hour, 50*time.Millisecond, dial)
	if got := m.Get("up"); got != "unknown" {
		t.Fatalf("before the first probe: %q, want unknown", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	want := map[string]string{"up": "online", "refuses": "refused", "silent": "offline", "nope": "unknown"}
	deadline := time.Now().Add(2 * time.Second)
	for {
		ok := true
		for id, w := range want {
			if m.Get(id) != w {
				ok = false
			}
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			for id, w := range want {
				t.Errorf("Get(%q) = %q, want %q", id, m.Get(id), w)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestReachReprobes(t *testing.T) {
	refused := make(chan struct{})
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		select {
		case <-refused:
			return nil, syscall.ECONNREFUSED
		default:
			c1, c2 := net.Pipe()
			c2.Close()
			return c1, nil
		}
	}
	m := New(map[string]string{"cam": "10.0.0.1:554"}, 20*time.Millisecond, time.Second, dial)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitFor(t, m, "cam", "online")
	close(refused)
	waitFor(t, m, "cam", "refused")
}

func waitFor(t *testing.T, m *Monitor, id, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for m.Get(id) != want {
		if time.Now().After(deadline) {
			t.Fatalf("Get(%q) = %q, want %q", id, m.Get(id), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// netSyscallErr wraps an errno the way os.SyscallError does.
type netSyscallErr struct{ err error }

func (e *netSyscallErr) Error() string { return "connect: " + e.err.Error() }
func (e *netSyscallErr) Unwrap() error { return e.err }

func TestSetTargetsDropsGoneCameras(t *testing.T) {
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		c2.Close()
		return c1, nil
	}
	m := New(map[string]string{"old": "10.0.0.1:554"}, time.Hour, time.Second, dial)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitFor(t, m, "old", "online")
	m.SetTargets(map[string]string{"new": "10.0.0.2:554"})
	if got := m.Get("old"); got != "unknown" {
		t.Errorf("gone camera: Get = %q, want unknown", got)
	}
	// every is an hour: only the prompt probe round can make "new" known.
	waitFor(t, m, "new", "online")
}

// A camera that is not online (a sleeping V380, woken in its phone app for
// about 90 s) is probed every Retry; online cameras keep the slow round.
func TestRetryReprobesOnlyCamerasNotOnline(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	awake := make(chan struct{})
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		calls[addr]++
		mu.Unlock()
		if addr == "10.0.0.2:8800" {
			select {
			case <-awake:
			default:
				<-ctx.Done() // asleep: no answer
				return nil, ctx.Err()
			}
		}
		c1, c2 := net.Pipe()
		c2.Close()
		return c1, nil
	}
	m := New(map[string]string{"tapo": "10.0.0.1:2020", "v380": "10.0.0.2:8800"}, time.Hour, 10*time.Millisecond, dial)
	m.Retry = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitFor(t, m, "v380", "offline")
	close(awake)
	waitFor(t, m, "v380", "online") // long before the hour-long round
	mu.Lock()
	defer mu.Unlock()
	if calls["10.0.0.1:2020"] != 1 {
		t.Errorf("online tapo probed %d times, want 1 (only the first round)", calls["10.0.0.1:2020"])
	}
}
