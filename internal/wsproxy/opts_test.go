package wsproxy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// serveWith puts px.ServeWith(o) behind a test server and dials it.
func serveWith(t *testing.T, r *rig, o Opts) *websocket.Conn {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { r.px.ServeWith(w, req, o) }))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws?src="+stream, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(-1)
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func TestServeWithFilterRewritesTheRequest(t *testing.T) {
	r := newRig(t, echo)
	c := serveWith(t, r, Opts{Filter: VideoOnly})
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"mse","value":"avc1.640029,mp4a.40.2"}`)); err != nil {
		t.Fatal(err)
	}
	_, got, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"type":"mse","value":"avc1.640029"}` {
		t.Fatalf("go2rtc got %s", got)
	}
}

func TestServeWithFilterRejectClosesClient(t *testing.T) {
	r := newRig(t, echo)
	c := serveWith(t, r, Opts{Filter: VideoOnly})
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"mse","value":"mp4a.40.2"}`)); err != nil {
		t.Fatal(err)
	}
	_, got, err := c.Read(ctx)
	if websocket.CloseStatus(err) != 4400 {
		t.Fatalf("want close 4400, got %q %v", got, err)
	}
}

func TestServeWithDoneCancels(t *testing.T) {
	r := newRig(t, echo)
	done := make(chan struct{})
	c := serveWith(t, r, Opts{Done: done})
	ctx := readCtx(t)
	if err := c.Write(ctx, websocket.MessageText, []byte(mseReq)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	close(done)
	rctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _, err := c.Read(rctx)
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("session still open after Done: %v", err)
	}
}
