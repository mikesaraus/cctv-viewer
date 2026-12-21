package wsproxy

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"cctv-viewer/internal/budget"
	"cctv-viewer/internal/guard"
	"cctv-viewer/internal/hub"
)

const (
	stream = "tc70-grid"
	camera = "tc70"
	// Verbatim from docs/notes/go2rtc-facts.md §2.
	frame401    = `{"type":"error","value":"mse: streams: wrong user/pass"}`
	frameCodecs = `{"type":"error","value":"mse: streams: codecs not matched: video:H265 =\u003e video:H264, audio:AAC"}`
	mseReq      = `{"type":"mse"}`
)

// upstream is a fake go2rtc /api/ws endpoint.
type upstream struct {
	addr string // host:port

	mu      sync.Mutex
	headers []http.Header
	dials   int
}

func (u *upstream) seen() (n int, hs []http.Header) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.dials, append([]http.Header(nil), u.headers...)
}

// newUpstream runs serve for every accepted WebSocket. Like coder/websocket's
// and go2rtc's defaults, it rejects an Origin whose host differs from Host.
func newUpstream(t *testing.T, serve func(ctx context.Context, c *websocket.Conn)) *upstream {
	t.Helper()
	u := &upstream{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.dials++
		u.headers = append(u.headers, r.Header.Clone())
		u.mu.Unlock()
		if r.URL.Path != "/api/ws" || r.URL.Query().Get("src") == "" {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(-1)
		serve(r.Context(), c)
	}))
	t.Cleanup(srv.Close)
	u.addr = strings.TrimPrefix(srv.URL, "http://")
	return u
}

// echo sends every message back.
func echo(ctx context.Context, c *websocket.Conn) {
	for {
		typ, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		if c.Write(ctx, typ, msg) != nil {
			return
		}
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	up     *upstream
	px     *Proxy
	gw     *httptest.Server
	h      *hub.Hub
	b      *budget.Budget
	clk    *clock
	holds  chan string // streams the hub started a holder for
	gwHost string
}

func newRig(t *testing.T, serve func(ctx context.Context, c *websocket.Conn)) *rig {
	t.Helper()
	return newRigLinger(t, serve, 50*time.Millisecond)
}

func newRigLinger(t *testing.T, serve func(ctx context.Context, c *websocket.Conn), linger time.Duration) *rig {
	t.Helper()
	up := newUpstream(t, serve)
	r := newRigAddr(t, up.addr, linger)
	r.up = up
	return r
}

// newRigAddr runs the proxy against any upstream address.
func newRigAddr(t *testing.T, addr string, linger time.Duration) *rig {
	t.Helper()
	r := &rig{clk: &clock{t: time.Unix(1_800_000_000, 0)}, holds: make(chan string, 8)}
	r.b = budget.New(20*time.Second, 10*time.Minute, 6, r.clk.now)
	r.h = hub.New(r.b, func(ctx context.Context, s string) error {
		r.holds <- s
		<-ctx.Done()
		return nil
	}, 60*time.Second, r.clk.now)
	g := guard.New(r.h, nil)
	px := New(Fixed(addr), r.h, g, hub.LookupMap(map[string]string{stream: camera})).(*Proxy)
	px.Linger = linger
	r.px = px
	r.gw = httptest.NewServer(px)
	t.Cleanup(r.gw.Close)
	r.gwHost = strings.TrimPrefix(r.gw.URL, "http://")
	return r
}

func (r *rig) dial(t *testing.T, src string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return r.dialHost(t, src, hdr, "")
}

// dialHost dials with an optional Host header override.
func (r *rig) dialHost(t *testing.T, src string, hdr http.Header, host string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws://"+r.gwHost+"/api/ws?src="+src, &websocket.DialOptions{HTTPHeader: hdr, Host: host})
	if c != nil {
		c.SetReadLimit(-1)
		t.Cleanup(func() { c.CloseNow() })
	}
	return c, resp, err
}

func body(resp *http.Response) string {
	if resp == nil || resp.Body == nil {
		return ""
	}
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func readCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestProxyPassesFramesBothWays(t *testing.T) {
	// go2rtc -> client: 7-bit, 16-bit and 64-bit payload lengths, text and
	// binary, sent after the client's mse request.
	down := []struct {
		typ  websocket.MessageType
		data []byte
	}{
		{websocket.MessageText, []byte(`{"type":"mse","value":"video/mp4; codecs=\"avc1.640029\""}`)},
		{websocket.MessageBinary, bytes.Repeat([]byte{0xAB}, 1000)},
		{websocket.MessageBinary, bytes.Repeat([]byte{0xCD}, 200_000)},
		{websocket.MessageText, bytes.Repeat([]byte("x"), 10_000)}, // text > 4 KiB: forwarded, not inspected
	}
	got := make(chan []byte, 1)
	r := newRig(t, func(ctx context.Context, c *websocket.Conn) {
		_, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		got <- msg
		for _, m := range down {
			if c.Write(ctx, m.typ, m.data) != nil {
				return
			}
		}
		_, _, _ = c.Read(ctx)
	})
	c, _, err := r.dial(t, stream, http.Header{"Cookie": {"session=secret-cookie"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := readCtx(t)
	// A 16-bit length request, as a browser listing many codecs sends.
	req := []byte(`{"type":"mse","value":"` + strings.Repeat("avc1.640029,", 20) + `flac"}`)
	if err := c.Write(ctx, websocket.MessageText, req); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		if !bytes.Equal(m, req) {
			t.Fatalf("go2rtc got %q, want the mse request unchanged", m)
		}
	case <-ctx.Done():
		t.Fatal("go2rtc never got the mse request")
	}
	for _, m := range down {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ != m.typ || !bytes.Equal(data, m.data) {
			t.Fatalf("client got a different %d-byte message", len(m.data))
		}
	}
	_, hs := r.up.seen()
	if len(hs) != 1 {
		t.Fatalf("upstream saw %d requests, want 1", len(hs))
	}
	for _, k := range []string{"Cookie", "Origin", "Sec-Websocket-Extensions"} {
		if v := hs[0].Get(k); v != "" {
			t.Errorf("upstream got %s: %q", k, v)
		}
	}
}

// Review fix M3 (ruling R19, MSE only): the client may send go2rtc only
// {"type":"mse"} requests. Anything else (a WebRTC offer would start a peer
// connection that outlives the WebSocket and the hub's accounting) is
// dropped, logged once per session, masked, and the session goes on.
func TestProxyForwardsOnlyMSERequests(t *testing.T) {
	r := newRig(t, echo) // echo: the first message back is the first one go2rtc got
	var mu sync.Mutex
	var logs []string
	r.px.Logf = func(f string, a ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(f, a...))
		mu.Unlock()
	}
	c, _, err := r.dial(t, stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := readCtx(t)
	send := func(typ websocket.MessageType, data string) {
		t.Helper()
		if err := c.Write(ctx, typ, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	send(websocket.MessageText, `{"type":"rtsp://user:secret@cam/x"}`) // the one logged: masked
	send(websocket.MessageText, `{"type":"webrtc/offer","value":"v=0 rtsp://user:secret@cam/x"}`)
	send(websocket.MessageText, `{"type":"webrtc/candidate","value":"candidate:1"}`)
	send(websocket.MessageBinary, `{"type":"webrtc/offer","value":"v=0"}`) // go2rtc parses binary as JSON too
	send(websocket.MessageBinary, mseReq)
	send(websocket.MessageText, `not json`)
	send(websocket.MessageText, `{"type":"mse"`+strings.Repeat(" ", 5000)+`}`) // over 4 KiB: not inspected, so dropped
	send(websocket.MessageBinary, string(bytes.Repeat([]byte{0xEE}, 200_000)))
	// A fragmented message, even one that would read as an mse request.
	w, err := c.Writer(ctx, websocket.MessageText)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`{"type":`))
	_, _ = w.Write([]byte(`"mse"}`))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	want := `{"type":"mse","value":"avc1.640029"}`
	send(websocket.MessageText, want)

	typ, got, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageText || string(got) != want {
		t.Fatalf("go2rtc first got %q, want only the mse request", got)
	}
	// The session goes on: a later mse request still passes.
	send(websocket.MessageText, mseReq)
	if _, got, err := c.Read(ctx); err != nil || string(got) != mseReq {
		t.Fatalf("after the drops: %q, %v", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(logs) != 1 {
		t.Fatalf("logs = %q, want one line per session", logs)
	}
	if !strings.Contains(logs[0], stream) || !strings.Contains(logs[0], "rtsp://***@cam/x") || strings.Contains(logs[0], "secret") {
		t.Errorf("log line %q should name the stream and the first dropped type, masked", logs[0])
	}
}

func TestProxyUnknownStream(t *testing.T) {
	r := newRig(t, echo)
	_, resp, err := r.dial(t, "nope", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("want 404, got resp=%v err=%v", resp, err)
	}
	if n, _ := r.up.seen(); n != 0 {
		t.Fatalf("upstream dialled %d times", n)
	}
}

func TestProxyBudget429(t *testing.T) {
	r := newRig(t, echo)
	if _, ok := r.b.Take(stream); !ok {
		t.Fatal("setup: first take refused")
	}
	r.clk.add(time.Second)
	_, resp, err := r.dial(t, stream, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("want 429, got resp=%v err=%v", resp, err)
	}
	if got := resp.Header.Get("Retry-After"); got != "19" {
		t.Fatalf("Retry-After = %q, want 19", got)
	}
	if n, _ := r.up.seen(); n != 0 {
		t.Fatalf("upstream dialled %d times", n)
	}
}

func TestBlockClosesProxiedConnection(t *testing.T) {
	r := newRig(t, echo)
	c, _, err := r.dial(t, stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(mseReq)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r.h.Block(camera, 10*time.Minute)
	if _, _, err := c.Read(ctx); err == nil {
		t.Fatal("read succeeded after Block")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("connection closed after %v, want < 1s", d)
	}
	_, resp, err := r.dial(t, stream, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || !strings.Contains(body(resp), `"login_rejected"`) {
		t.Fatalf("want 403 login_rejected after Block, got resp=%v err=%v", resp, err)
	}
	select {
	case s := <-r.holds:
		t.Fatalf("holder started for %s on a blocked camera", s)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestProxySniffsErrorFrame(t *testing.T) {
	r := newRig(t, func(ctx context.Context, c *websocket.Conn) {
		if _, _, err := c.Read(ctx); err != nil { // the mse request
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(frame401))
		_, _, _ = c.Read(ctx) // go2rtc keeps the socket open after the error
	})
	c, _, err := r.dial(t, stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(mseReq)); err != nil {
		t.Fatal(err)
	}
	typ, got, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageText || string(got) != frame401 {
		t.Fatalf("client got %q, want the error frame unchanged", got)
	}
	// The guard runs just after the frame is forwarded.
	deadline := time.Now().Add(time.Second)
	for !r.h.State(camera, nil).Rejected {
		if time.Now().After(deadline) {
			t.Fatal("camera not blocked after the 401 frame")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, _, err := c.Read(ctx); err == nil {
		t.Fatal("session not closed after the block")
	}
	select {
	case s := <-r.holds:
		t.Fatalf("holder started for %s after a login rejection", s)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestProxyOrigin(t *testing.T) {
	r := newRig(t, echo)
	_, resp, err := r.dial(t, stream, http.Header{"Origin": {"http://evil.example"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || !strings.Contains(body(resp), `"bad_origin"`) {
		t.Fatalf("evil origin: want 403 bad_origin, got resp=%v err=%v", resp, err)
	}
	_, port, _ := net.SplitHostPort(r.gwHost)
	host, _, _ := net.SplitHostPort(r.gwHost)
	_, resp, err = r.dial(t, stream, http.Header{"Origin": {"http://" + host + ":9999"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || !strings.Contains(body(resp), `"bad_origin"`) {
		t.Fatalf("same host, other port: want 403 bad_origin, got resp=%v err=%v", resp, err)
	}
	if n, _ := r.up.seen(); n != 0 {
		t.Fatal("upstream dialled for a bad origin")
	}

	c, resp, err := r.dial(t, stream, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("no origin: want 101, got resp=%v err=%v", resp, err)
	}
	c.Close(websocket.StatusNormalClosure, "")
	r.clk.add(time.Minute) // past the budget gap, in case the holder ended

	c, resp, err = r.dial(t, stream, http.Header{"Origin": {"http://" + r.gwHost}})
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("same origin: want 101, got resp=%v err=%v", resp, err)
	}
	c.Close(websocket.StatusNormalClosure, "")
	r.clk.add(time.Minute)

	// Host names compare case-insensitively.
	c, resp, err = r.dialHost(t, stream, http.Header{"Origin": {"HTTP://CAM.LOCAL:" + port}}, "cam.local:"+port)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("origin differing only in case: want 101, got resp=%v err=%v", resp, err)
	}
	c.Close(websocket.StatusNormalClosure, "")

	_, hs := r.up.seen()
	if len(hs) != 3 {
		t.Fatalf("upstream saw %d requests, want 3", len(hs))
	}
	for _, h := range hs {
		if v := h.Get("Origin"); v != "" {
			t.Fatalf("upstream got Origin %q", v)
		}
	}
}

// Ruling R12: a session that the client ends cleanly hands the stream to the
// grace holder; one that the upstream ends, or that saw an error frame, does not.
func TestProxyReleaseHealthy(t *testing.T) {
	t.Run("client closes", func(t *testing.T) {
		r := newRig(t, echo)
		c, _, err := r.dial(t, stream, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx := readCtx(t)
		_ = c.Write(ctx, websocket.MessageText, []byte(mseReq))
		_, _, _ = c.Read(ctx)
		c.Close(websocket.StatusNormalClosure, "")
		select {
		case s := <-r.holds:
			if s != stream {
				t.Fatalf("holder for %s", s)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no holder after a clean client close")
		}
	})
	t.Run("client drops TCP", func(t *testing.T) {
		r := newRig(t, echo)
		c, _, err := r.dial(t, stream, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx := readCtx(t)
		_ = c.Write(ctx, websocket.MessageText, []byte(mseReq))
		_, _, _ = c.Read(ctx)
		c.CloseNow()
		select {
		case <-r.holds:
		case <-time.After(2 * time.Second):
			t.Fatal("no holder after the client went away")
		}
	})
	t.Run("upstream closes", func(t *testing.T) {
		r := newRig(t, func(ctx context.Context, c *websocket.Conn) {
			_, _, _ = c.Read(ctx)
			c.Close(websocket.StatusNormalClosure, "source ended")
		})
		c, _, err := r.dial(t, stream, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx := readCtx(t)
		_ = c.Write(ctx, websocket.MessageText, []byte(mseReq))
		if _, _, err := c.Read(ctx); err == nil {
			t.Fatal("want the close")
		}
		select {
		case <-r.holds:
			t.Fatal("holder started after the upstream ended")
		case <-time.After(200 * time.Millisecond):
		}
	})
	t.Run("error frame then client closes", func(t *testing.T) {
		r := newRig(t, func(ctx context.Context, c *websocket.Conn) {
			_, _, _ = c.Read(ctx)
			_ = c.Write(ctx, websocket.MessageText, []byte(frameCodecs))
			_, _, _ = c.Read(ctx)
		})
		c, _, err := r.dial(t, stream, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx := readCtx(t)
		_ = c.Write(ctx, websocket.MessageText, []byte(mseReq))
		if _, got, err := c.Read(ctx); err != nil || string(got) != frameCodecs {
			t.Fatalf("got %q, %v", got, err)
		}
		c.Close(websocket.StatusNormalClosure, "")
		select {
		case <-r.holds:
			t.Fatal("holder started after an error frame")
		case <-time.After(200 * time.Millisecond):
		}
		if r.h.State(camera, nil).Rejected {
			t.Fatal("non-auth error blocked the camera")
		}
	})
}

func TestProxyRejectsPlainHTTP(t *testing.T) {
	r := newRig(t, echo)
	resp, err := http.Get(r.gw.URL + "/api/ws?src=" + stream)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
	if st := r.h.State(camera, []string{stream}); st.Wait != 0 {
		t.Fatal("a plain GET spent a camera login")
	}
}

// streaming is a fake go2rtc that, after the mse request, sends a binary
// frame every 10 ms (and the error frame when errNow fires), and reports when
// its connection ends.
func streaming(ended chan<- time.Time, errNow <-chan struct{}, errFrame string) func(ctx context.Context, c *websocket.Conn) {
	return func(ctx context.Context, c *websocket.Conn) {
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		if errFrame != "" && errNow == nil {
			_ = c.Write(ctx, websocket.MessageText, []byte(errFrame))
		}
		gone := make(chan struct{})
		go func() {
			for {
				if _, _, err := c.Read(ctx); err != nil {
					ended <- time.Now()
					close(gone)
					return
				}
			}
		}()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-gone:
				return
			case <-errNow:
				errNow = nil
				_ = c.Write(ctx, websocket.MessageText, []byte(errFrame))
			case <-tick.C:
				_ = c.Write(ctx, websocket.MessageBinary, []byte("frame"))
			}
		}
	}
}

func startSession(t *testing.T, r *rig) *websocket.Conn {
	t.Helper()
	c, _, err := r.dial(t, stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(mseReq)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	return c
}

func waitEnded(t *testing.T, ended <-chan time.Time) time.Time {
	t.Helper()
	select {
	case at := <-ended:
		return at
	case <-time.After(3 * time.Second):
		t.Fatal("upstream connection never closed")
		return time.Time{}
	}
}

// Ruling R14: after a healthy release the upstream stays open for Linger.
func TestProxyLingersAfterHealthyRelease(t *testing.T) {
	const linger = 400 * time.Millisecond
	for _, tc := range []struct {
		name  string
		close func(c *websocket.Conn) error
	}{
		{"client close frame", func(c *websocket.Conn) error { return c.Close(websocket.StatusNormalClosure, "") }},
		{"client drops TCP", func(c *websocket.Conn) error { return c.CloseNow() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ended := make(chan time.Time, 1)
			r := newRigLinger(t, streaming(ended, nil, ""), linger)
			c := startSession(t, r)
			start := time.Now()
			if err := tc.close(c); err != nil {
				t.Fatalf("client close: %v (the proxy must answer the close frame)", err)
			}
			if d := time.Since(start); d > linger/2 {
				t.Fatalf("client close took %v; the client side must not wait for the linger", d)
			}
			select {
			case <-r.holds:
			case <-time.After(2 * time.Second):
				t.Fatal("no holder after a healthy release")
			}
			if d := waitEnded(t, ended).Sub(start); d < linger-50*time.Millisecond || d > linger+time.Second {
				t.Fatalf("upstream closed %v after the client, want about %v", d, linger)
			}
		})
	}
}

func TestProxyClosesUpstreamAtOnceWhenUnhealthy(t *testing.T) {
	ended := make(chan time.Time, 1)
	r := newRigLinger(t, streaming(ended, nil, frameCodecs), 2*time.Second)
	c := startSession(t, r) // the first message read is the error frame
	start := time.Now()
	_ = c.Close(websocket.StatusNormalClosure, "")
	if d := waitEnded(t, ended).Sub(start); d > 300*time.Millisecond {
		t.Fatalf("upstream closed %v after the client; want at once after an error frame", d)
	}
}

func TestProxyErrorFrameEndsLinger(t *testing.T) {
	ended := make(chan time.Time, 1)
	errNow := make(chan struct{})
	r := newRigLinger(t, streaming(ended, errNow, frameCodecs), 2*time.Second)
	c := startSession(t, r)
	_ = c.Close(websocket.StatusNormalClosure, "")
	<-r.holds // healthy release
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	close(errNow)
	if d := waitEnded(t, ended).Sub(start); d > 300*time.Millisecond {
		t.Fatalf("upstream closed %v after the error frame; want at once", d)
	}
}

// Ruling R15: go2rtc failures are logged, masked, without request secrets.
func TestProxyLogsUpstreamFailureMasked(t *testing.T) {
	// A fake go2rtc that refuses the upgrade with credentials in its status line.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				br := bufio.NewReader(conn)
				for {
					line, err := br.ReadString('\n')
					if err != nil || line == "\r\n" {
						break
					}
				}
				fmt.Fprint(conn, "HTTP/1.1 500 rtsp://user:camsecret@10.0.0.9/stream1 failed\r\nContent-Length: 0\r\n\r\n")
			}()
		}
	}()
	// A closed port for the dial failure.
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := dead.Addr().String()
	dead.Close()

	for _, tc := range []struct{ name, upstream, want string }{
		{"handshake refused", ln.Addr().String(), "rtsp://***@"},
		{"dial failure", deadAddr, "refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := budget.New(20*time.Second, 10*time.Minute, 6, time.Now)
			h := hub.New(b, func(ctx context.Context, _ string) error { <-ctx.Done(); return nil }, time.Minute, time.Now)
			px := New(Fixed(tc.upstream), h, guard.New(h, nil), hub.LookupMap(map[string]string{stream: camera})).(*Proxy)
			var mu sync.Mutex
			var logs []string
			px.Logf = func(f string, a ...any) {
				mu.Lock()
				logs = append(logs, fmt.Sprintf(f, a...))
				mu.Unlock()
			}
			gw := httptest.NewServer(px)
			defer gw.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(gw.URL, "http")+"/api/ws?src="+stream,
				&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {"session=cookiesecret"}, "Authorization": {"Basic authsecret"}}})
			if err == nil || resp == nil || resp.StatusCode != http.StatusBadGateway {
				t.Fatalf("want 502, got resp=%v err=%v", resp, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(logs) != 1 {
				t.Fatalf("logs = %q, want one line", logs)
			}
			line := logs[0]
			if !strings.Contains(line, stream) || !strings.Contains(line, tc.want) {
				t.Fatalf("log %q lacks the stream or %q", line, tc.want)
			}
			for _, secret := range []string{"camsecret", "user:", "cookiesecret", "authsecret"} {
				if strings.Contains(line, secret) {
					t.Fatalf("log leaks %q: %q", secret, line)
				}
			}
		})
	}
}

// Review fix: a session that got a go2rtc error frame must not keep the stream
// warm, or later viewers would skip the login budget.
func TestProxyErrorFrameEndsSession(t *testing.T) {
	r := newRig(t, func(ctx context.Context, c *websocket.Conn) {
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(frameCodecs))
		_, _, _ = c.Read(ctx) // go2rtc keeps the socket open after an error
	})
	c, _, err := r.dial(t, stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(mseReq)); err != nil {
		t.Fatal(err)
	}
	if _, got, err := c.Read(ctx); err != nil || string(got) != frameCodecs {
		t.Fatalf("client got %q, %v; want the error frame unchanged", got, err)
	}
	start := time.Now()
	if _, _, err := c.Read(ctx); err == nil {
		t.Fatal("session still open after the error frame")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("session closed %v after the error frame", d)
	}
	r.clk.add(time.Second) // a second viewer, well within the 20 s gap
	_, resp, err := r.dial(t, stream, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second viewer: want 429, got resp=%v err=%v", resp, err)
	}
	if n, _ := r.up.seen(); n != 1 {
		t.Fatalf("upstream dialled %d times, want 1", n)
	}
	if r.h.State(camera, nil).Rejected {
		t.Fatal("non-auth error blocked the camera")
	}
}

// Review fix: after go2rtc's close frame everything closes within
// closeDeadline, even if neither peer finishes the close handshake.
func TestProxyCloseDeadline(t *testing.T) {
	// Raw fake go2rtc: upgrades, reads the mse request, sends a close frame
	// and then neither replies nor closes TCP. Reports when its conn ends.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	sentClose := make(chan time.Time, 1)
	upEnded := make(chan time.Time, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		if _, err := readHead(br); err != nil {
			return
		}
		fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
		if _, err := br.ReadByte(); err != nil { // start of the client's mse frame
			return
		}
		_, _ = conn.Write([]byte{0x88, 0x02, 0x03, 0xE8}) // close 1000
		sentClose <- time.Now()
		_, _ = io.Copy(io.Discard, br)
		upEnded <- time.Now()
	}()
	r := newRigAddr(t, ln.Addr().String(), 50*time.Millisecond)

	// Raw client that also never answers the close.
	cl, err := net.Dial("tcp", r.gwHost)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	fmt.Fprintf(cl, "GET /api/ws?src=%s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n", stream, r.gwHost)
	cbr := bufio.NewReader(cl)
	head, err := readHead(cbr)
	if err != nil || !strings.HasPrefix(head, "HTTP/1.1 101") {
		t.Fatalf("handshake: %q, %v", head, err)
	}
	mse := append([]byte{0x81, 0x80 | byte(len(mseReq)), 0, 0, 0, 0}, mseReq...) // masked with key 0
	if _, err := cl.Write(mse); err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, 4)
	if _, err := io.ReadFull(cbr, frame); err != nil || frame[0] != 0x88 {
		t.Fatalf("client got % x, %v; want the close frame", frame, err)
	}
	sent := <-sentClose
	select {
	case at := <-upEnded:
		if d := at.Sub(sent); d < closeDeadline-200*time.Millisecond || d > closeDeadline+time.Second {
			t.Fatalf("upstream closed %v after its close frame, want about %v", d, closeDeadline)
		}
	case <-time.After(closeDeadline + 2*time.Second):
		t.Fatal("upstream never closed")
	}
	_ = cl.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := cbr.ReadByte(); err != io.EOF {
		t.Fatalf("client conn: %v, want EOF (closed by the proxy)", err)
	}
}

func readHead(br *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return b.String(), err
		}
		b.WriteString(line)
		if line == "\r\n" {
			return b.String(), nil
		}
	}
}

// Ruling R24: hub.Drop (go2rtc's source for the stream failed) ends the
// proxied session at once, unhealthy (no holder), without blocking the camera.
func TestDropClosesProxiedConnection(t *testing.T) {
	r := newRig(t, echo)
	c, _, err := r.dial(t, stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(mseReq)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r.h.Drop(stream)
	if _, _, err := c.Read(ctx); err == nil {
		t.Fatal("read succeeded after Drop")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("connection closed after %v, want < 1s", d)
	}
	select {
	case s := <-r.holds:
		t.Fatalf("holder started for %s after Drop", s)
	case <-time.After(100 * time.Millisecond):
	}
	if r.h.State(camera, nil).Rejected {
		t.Fatal("Drop blocked the camera")
	}
	// The stream is cold again: a reconnect inside the 20 s gap waits.
	_, resp, err := r.dial(t, stream, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("want 429 after Drop, got resp=%v err=%v", resp, err)
	}
}

// A Drop while the proxy is still waiting for go2rtc's handshake answer is
// not a login rejection: the client must not be told login_rejected.
func TestDropDuringHandshakeIsNotLoginRejected(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // go2rtc that never answers
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	r := newRigAddr(t, ln.Addr().String(), 50*time.Millisecond)
	type result struct {
		resp *http.Response
		err  error
	}
	done := make(chan result, 1)
	go func() {
		_, resp, err := r.dial(t, stream, nil)
		done <- result{resp, err}
	}()
	select {
	case conn := <-accepted:
		defer conn.Close()
	case <-time.After(3 * time.Second):
		t.Fatal("proxy never dialled go2rtc")
	}
	r.h.Drop(stream)
	res := <-done
	if res.err == nil || res.resp == nil {
		t.Fatalf("want a refused upgrade, got resp=%v err=%v", res.resp, res.err)
	}
	if res.resp.StatusCode == http.StatusForbidden || strings.Contains(body(res.resp), "login_rejected") {
		t.Fatalf("Drop reported as a login rejection: %d %s", res.resp.StatusCode, body(res.resp))
	}
	if res.resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", res.resp.StatusCode)
	}
}

// twoStreams runs the proxy for streams "a" (camera A) and "b" (camera B)
// against a fake go2rtc that streams frames and reports, per stream, when
// its upstream connection ends.
func twoStreams(t *testing.T, linger time.Duration) (px *Proxy, gwHost string, ended map[string]chan time.Time, holds chan string) {
	t.Helper()
	ended = map[string]chan time.Time{"a": make(chan time.Time, 4), "b": make(chan time.Time, 4)}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ch, ok := ended[r.URL.Query().Get("src")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		streaming(ch, nil, "")(r.Context(), c)
	}))
	t.Cleanup(up.Close)
	holds = make(chan string, 8)
	h := hub.New(budget.New(20*time.Second, 10*time.Minute, 6, time.Now), func(ctx context.Context, s string) error {
		holds <- s
		<-ctx.Done()
		return nil
	}, time.Minute, time.Now)
	px = New(Fixed(strings.TrimPrefix(up.URL, "http://")), h, guard.New(h, nil), hub.LookupMap(map[string]string{"a": "camA", "b": "camB"})).(*Proxy)
	px.Linger = linger
	gw := httptest.NewServer(px)
	t.Cleanup(gw.Close)
	return px, strings.TrimPrefix(gw.URL, "http://"), ended, holds
}

func openStream(t *testing.T, gwHost, src string) *websocket.Conn {
	t.Helper()
	ctx := readCtx(t)
	c, _, err := websocket.Dial(ctx, "ws://"+gwHost+"/api/ws?src="+src, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	if err := c.Write(ctx, websocket.MessageText, []byte(mseReq)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	return c
}

// Ruling R24 polish: a lingering upstream (R14) has left the hub, so only the
// proxy can end it when the stream's producer fails.
func TestProxyDropClosesLingeringUpstream(t *testing.T) {
	const linger = 2 * time.Second
	px, gwHost, ended, holds := twoStreams(t, linger)
	a, b := openStream(t, gwHost, "a"), openStream(t, gwHost, "b")
	_ = a.Close(websocket.StatusNormalClosure, "") // healthy: both upstreams linger
	_ = b.Close(websocket.StatusNormalClosure, "")
	for range 2 {
		select {
		case <-holds:
		case <-time.After(2 * time.Second):
			t.Fatal("no holder after a healthy release")
		}
	}
	start := time.Now()
	px.Drop("a")
	select {
	case at := <-ended["a"]:
		if d := at.Sub(start); d > 300*time.Millisecond {
			t.Fatalf("lingering upstream of a closed %v after Drop, want at once", d)
		}
	case <-time.After(time.Second):
		t.Fatal("lingering upstream of a not closed by Drop")
	}
	select {
	case <-ended["b"]:
		t.Fatal("Drop(a) closed b's lingering upstream")
	case <-time.After(500 * time.Millisecond):
	}
}

// The proxy's Drop alone (before or without the hub's) ends a live session
// unhealthy: no holder.
func TestProxyDropEndsLiveSessionUnhealthy(t *testing.T) {
	px, gwHost, ended, holds := twoStreams(t, 2*time.Second)
	a := openStream(t, gwHost, "a")
	px.Drop("a")
	if _, _, err := a.Read(readCtx(t)); err == nil {
		// frames may still be in flight; the socket must end soon
		for err == nil {
			_, _, err = a.Read(readCtx(t))
		}
	}
	waitEnded(t, ended["a"])
	select {
	case s := <-holds:
		t.Fatalf("holder started for %s after Drop", s)
	case <-time.After(100 * time.Millisecond):
	}
}

// flood is a fake go2rtc that, after the mse request, sends 32 KiB binary
// frames as fast as the proxy takes them, until its connection ends.
func flood(ctx context.Context, c *websocket.Conn) {
	if _, _, err := c.Read(ctx); err != nil {
		return
	}
	ctx = c.CloseRead(ctx)
	chunk := make([]byte, 32<<10)
	for c.Write(ctx, websocket.MessageBinary, chunk) == nil {
	}
}

// Review fix I1: a client that stops reading (a backgrounded phone) must not
// hold the session, and so the camera, for good. The blocked write times out
// and the session ends as if the client had left: released healthy, so the
// grace holder takes over.
func TestProxyStalledClientEndsSession(t *testing.T) {
	const timeout = 300 * time.Millisecond
	r := newRig(t, flood)
	r.px.ClientWriteTimeout = timeout

	cl, err := net.Dial("tcp", r.gwHost)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	_ = cl.(*net.TCPConn).SetReadBuffer(4096) // fill up quickly
	fmt.Fprintf(cl, "GET /api/ws?src=%s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n", stream, r.gwHost)
	if head, err := readHead(bufio.NewReader(cl)); err != nil || !strings.HasPrefix(head, "HTTP/1.1 101") {
		t.Fatalf("handshake: %q, %v", head, err)
	}
	mse := append([]byte{0x81, 0x80 | byte(len(mseReq)), 0, 0, 0, 0}, mseReq...) // masked with key 0
	start := time.Now()
	if _, err := cl.Write(mse); err != nil {
		t.Fatal(err)
	}
	// From here on the client reads nothing.
	select {
	case s := <-r.holds:
		if s != stream {
			t.Fatalf("holder for %s", s)
		}
		if d := time.Since(start); d < timeout {
			t.Fatalf("session ended after %v, before the %v write timeout", d, timeout)
		}
	case <-time.After(timeout + 5*time.Second):
		t.Fatal("a client that stopped reading still holds its session")
	}
	if st := r.h.State(camera, nil); st.Rejected {
		t.Fatal("a stalled client blocked the camera")
	}
}

// The stream map is read through the lookup func on every request, so a
// reload can swap it live.
func TestProxyUnknownStreamViaLookup(t *testing.T) {
	r := newRig(t, echo)
	var mu sync.Mutex
	known := map[string]string{}
	r.px.streamCamera = func(s string) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		c, ok := known[s]
		return c, ok
	}
	_, resp, err := r.dial(t, "nope", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("want 404, got resp=%v err=%v", resp, err)
	}
	if n, _ := r.up.seen(); n != 0 {
		t.Fatalf("upstream dialled %d times", n)
	}
}

// Each camera type has its own go2rtc: the proxy dials the one of the stream.
func TestProxyDialsTheStreamsGo2rtc(t *testing.T) {
	var asked []string
	up := func(stream string) string {
		asked = append(asked, stream)
		return "127.0.0.1:1" // refused: only the choice matters here
	}
	h := hub.New(budget.New(20*time.Second, 10*time.Minute, 6, time.Now), func(ctx context.Context, _ string) error { <-ctx.Done(); return nil }, time.Minute, time.Now)
	px := New(up, h, guard.New(h, nil), hub.LookupMap(map[string]string{"v1": "camV"})).(*Proxy)
	srv := httptest.NewServer(px)
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/ws?src=v1", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
	if !slices.Equal(asked, []string{"v1"}) {
		t.Errorf("upstream asked for %v, want [v1]", asked)
	}
}

// OnClientGone runs when the viewer's side closes, before the linger ends,
// so a public viewer's slot can be freed at once.
func TestProxyOnClientGoneBeforeLinger(t *testing.T) {
	const linger = 2 * time.Second
	ended := make(chan time.Time, 1)
	r := newRigLinger(t, streaming(ended, nil, ""), linger)
	gone := make(chan time.Time, 1)
	r.gw.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.px.ServeWith(w, req, Opts{OnClientGone: func() { gone <- time.Now() }})
	})
	c := startSession(t, r)
	start := time.Now()
	_ = c.Close(websocket.StatusNormalClosure, "")
	select {
	case at := <-gone:
		if d := at.Sub(start); d > linger/4 {
			t.Fatalf("OnClientGone ran %v after the client closed; want before the %v linger", d, linger)
		}
	case <-time.After(linger + time.Second):
		t.Fatal("OnClientGone never ran")
	}
	select {
	case <-gone:
		t.Fatal("OnClientGone ran twice")
	case <-time.After(100 * time.Millisecond):
	}
}
