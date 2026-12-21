package holder

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"cctv-viewer/internal/budget"
	"cctv-viewer/internal/guard"
	"cctv-viewer/internal/hub"
)

type seen struct {
	header http.Header
	src    string
	first  string
}

// fakeGo2rtc accepts /api/ws, reports the request and the first text message,
// then runs serve.
func fakeGo2rtc(t *testing.T, serve func(ctx context.Context, c *websocket.Conn)) (string, <-chan seen) {
	t.Helper()
	ch := make(chan seen, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ws" {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, msg, err := c.Read(r.Context())
		if err != nil || typ != websocket.MessageText {
			return
		}
		ch <- seen{header: r.Header.Clone(), src: r.URL.Query().Get("src"), first: string(msg)}
		serve(r.Context(), c)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://"), ch
}

func newHub() *hub.Hub {
	b := budget.New(20*time.Second, 10*time.Minute, 6, time.Now)
	return hub.New(b, func(ctx context.Context, _ string) error { <-ctx.Done(); return nil }, time.Minute, time.Now)
}

func TestMSESendsRequestAndReadsUntilCancelled(t *testing.T) {
	up, seenCh := fakeGo2rtc(t, func(ctx context.Context, c *websocket.Conn) {
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"mse","value":"video/mp4; codecs=\"avc1.420029\""}`))
		big := make([]byte, 200_000) // larger than the default read limit
		for ctx.Err() == nil {
			if c.Write(ctx, websocket.MessageBinary, big) != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
	h := newHub()
	hold := MSE(up, guard.New(h, nil), hub.LookupMap(map[string]string{"tc70-grid": "tc70"}))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- hold(ctx, "tc70-grid") }()

	s := <-seenCh
	if s.first != MSERequest {
		t.Fatalf("first message = %s, want %s", s.first, MSERequest)
	}
	if s.src != "tc70-grid" {
		t.Fatalf("src = %q", s.src)
	}
	if v := s.header.Get("Origin"); v != "" {
		t.Fatalf("holder sent Origin %q", v)
	}
	select {
	case err := <-done:
		t.Fatalf("holder returned early: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("holder did not return after ctx was cancelled")
	}
	if h.State("tc70", nil).Rejected {
		t.Fatal("camera blocked without an error frame")
	}
}

func TestMSEPassesTextFramesToGuard(t *testing.T) {
	up, _ := fakeGo2rtc(t, func(ctx context.Context, c *websocket.Conn) {
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"error","value":"mse: streams: wrong user/pass"}`))
		_, _, _ = c.Read(ctx) // hold the connection open, like go2rtc does
	})
	h := newHub()
	hold := MSE(up, guard.New(h, nil), hub.LookupMap(map[string]string{"tc70-grid": "tc70"}))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := hold(ctx, "tc70-grid")
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("holder err = %v, want it to end on the error frame", err)
	}
	if st := h.State("tc70", nil); !st.Rejected {
		t.Fatal("auth error frame did not block the camera")
	}
}

func TestMSEEndsOnOtherErrorFrame(t *testing.T) {
	up, _ := fakeGo2rtc(t, func(ctx context.Context, c *websocket.Conn) {
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"error","value":"mse: streams: codecs not matched: video:H265 =\u003e video:H264, audio:AAC"}`))
		_, _, _ = c.Read(ctx)
	})
	h := newHub()
	hold := MSE(up, guard.New(h, nil), hub.LookupMap(map[string]string{"v380-grid": "v380"}))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := hold(ctx, "v380-grid")
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("holder err = %v, want it to end on the error frame (source is not open)", err)
	}
	if strings.Contains(err.Error(), "codecs") {
		t.Fatalf("holder error carries frame text: %v", err)
	}
	if h.State("v380", nil).Rejected {
		t.Fatal("non-auth error blocked the camera")
	}
}

func TestMSEUnknownStream(t *testing.T) {
	h := newHub()
	hold := MSE("127.0.0.1:1", guard.New(h, nil), hub.LookupMap(map[string]string{}))
	if err := hold(context.Background(), "nope"); err == nil {
		t.Fatal("want error for unknown stream")
	}
}

// The holder starts while the stream is already playing. If it asked for a
// track the viewers did not ask for (audio), go2rtc would reconnect to the
// camera to add it: an extra camera login outside the budget.
func TestMSERequestAsksForVideoOnly(t *testing.T) {
	for _, audio := range []string{"mp4a", "flac", "opus"} {
		if strings.Contains(MSERequest, audio) {
			t.Errorf("MSERequest asks for audio codec %s: %s", audio, MSERequest)
		}
	}
	for _, video := range []string{"avc1.640029", "hvc1.1.6.L153.B0"} {
		if !strings.Contains(MSERequest, video) {
			t.Errorf("MSERequest lacks video codec %s", video)
		}
	}
}
