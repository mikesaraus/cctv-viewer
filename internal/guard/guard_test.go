package guard

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"cctv-viewer/internal/budget"
	"cctv-viewer/internal/hub"
)

// Verbatim frames from docs/notes/go2rtc-facts.md (Task 3 spike).
const (
	frame401       = `{"type":"error","value":"mse: streams: wrong user/pass"}`
	frame401Masked = `{"type":"error","value":"mse: streams: *** user/pass"}`
	frame403       = `{"type":"error","value":"mse: streams: wrong response on DESCRIBE"}`
	frameCodecs    = `{"type":"error","value":"mse: streams: codecs not matched: video:H265 =\u003e video:H264, audio:AAC"}`
	frameMSE       = `{"type":"mse","value":"video/mp4; codecs=\"avc1.420029\""}`
	// V380: patch 0003 makes the decoder print this and exit 2. Whether
	// go2rtc's error frame for an exec: start failure carries the decoder's
	// stderr is not confirmed live; the frame shape here is assumed.
	frameV380Rejected = `{"type":"error","value":"mse: streams: exec/pipe: [V380] giving up, no retry in video mode: login rejected by camera"}`
)

func TestGuardIsAuthFailure(t *testing.T) {
	cases := []struct {
		frame   string
		isError bool
		auth    bool
	}{
		{frame401, true, true},
		{frame401Masked, true, true},
		{frame403, true, true},
		{frameV380Rejected, true, true},
		{frameCodecs, true, false},
		{frameMSE, false, false},
		{`not json`, false, false},
		{`{"type":"error","value":42}`, false, false},
	}
	for _, c := range cases {
		v, ok := ErrorValue([]byte(c.frame))
		if ok != c.isError {
			t.Errorf("ErrorValue(%s) ok = %v, want %v", c.frame, ok, c.isError)
			continue
		}
		if got := ok && IsAuthFailure(v); got != c.auth {
			t.Errorf("auth failure for %s = %v, want %v", c.frame, got, c.auth)
		}
	}
	if v, _ := ErrorValue([]byte(frameCodecs)); v != "mse: streams: codecs not matched: video:H265 => video:H264, audio:AAC" {
		t.Errorf("ErrorValue did not decode the value: %q", v)
	}
}

func newHub(now func() time.Time) *hub.Hub {
	b := budget.New(20*time.Second, 10*time.Minute, 6, now)
	hold := func(ctx context.Context, _ string) error { <-ctx.Done(); return nil }
	return hub.New(b, hold, 60*time.Second, now)
}

func TestGuardBlocksCameraOnAuthFailure(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	var mu sync.Mutex
	cur := t0
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return cur }
	h := newHub(now)
	var logs []string
	g := New(h, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })

	g.Observe("tc70", frameMSE)
	g.Observe("tc70", frameCodecs)
	if st := h.State("tc70", nil); st.Rejected {
		t.Fatal("non-auth frames blocked the camera")
	}
	if len(logs) != 0 {
		t.Fatalf("non-auth frames logged: %q", logs)
	}

	g.Observe("tc70", frame401)
	st := h.State("tc70", nil)
	if !st.Rejected || st.Wait != 10*time.Minute {
		t.Fatalf("tc70 state = %+v, want rejected for 10m", st)
	}
	if other := h.State("v380", nil); other.Rejected {
		t.Fatal("other camera blocked too")
	}
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "login rejected: tc70") {
		t.Fatalf("logs = %q, want one 'login rejected: tc70' line", logs)
	}
	if strings.Contains(logs[0], "mse: streams") || strings.Contains(logs[0], "wrong") {
		t.Fatalf("log line leaks frame text beyond the matched fragment: %q", logs[0])
	}

	mu.Lock()
	cur = t0.Add(10*time.Minute + time.Second)
	mu.Unlock()
	if st := h.State("tc70", nil); st.Rejected {
		t.Fatal("block did not expire after 10 min")
	}

	g.Observe("v380", frameV380Rejected)
	if st := h.State("v380", nil); !st.Rejected {
		t.Fatal("V380 login rejection did not block the camera")
	}
}
