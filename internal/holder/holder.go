// Package holder provides the hub's grace holder for go2rtc: a WebSocket MSE
// consumer that keeps a stream's camera source open while nobody is watching.
package holder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"

	"github.com/coder/websocket"

	"cctv-viewer/internal/guard"
	"cctv-viewer/internal/hub"
	"cctv-viewer/internal/mask"
)

// MSERequest is the request a go2rtc /api/ws client must send to become a
// consumer (docs/notes/go2rtc-facts.md §4); without it go2rtc opens no source.
// Video only: the holder starts on a stream that is already playing, and a
// consumer asking for a track the connection lacks (audio) makes go2rtc
// reconnect to the camera to add it, an extra login outside the budget. The
// page's players ask for audio from the start, so the camera connection has
// it whenever they want it (docs/superpowers/specs/2026-12-20-tapo-sound-design.md).
const MSERequest = `{"type":"mse","value":"avc1.640029,avc1.64002A,avc1.640033,hvc1.1.6.L153.B0"}`

// maxText is the largest text frame passed to the guard.
const maxText = 4096

// errUpstream: go2rtc reported an error, so the camera source is not open and
// holding the WebSocket would only make the hub believe it is.
var errUpstream = errors.New("go2rtc sent an error frame")

// MSE returns a hub.Holder that dials ws://<upstream>/api/ws?src=<stream>
// (no Origin), sends MSERequest and reads until ctx is done. Text frames go to
// g (so a login rejection blocks the camera); binary frames are discarded.
// It returns early if the connection ends or go2rtc sends an error frame.
func MSE(upstream string, g *guard.Guard, streamCamera hub.StreamLookup) hub.Holder {
	return func(ctx context.Context, stream string) error {
		camera, ok := streamCamera(stream)
		if !ok {
			return fmt.Errorf("unknown stream %q", stream)
		}
		u := "ws://" + upstream + "/api/ws?src=" + url.QueryEscape(stream)
		c, _, err := websocket.Dial(ctx, u, nil)
		if err != nil {
			return errors.New(mask.String(err.Error()))
		}
		defer c.CloseNow()
		c.SetReadLimit(-1) // fMP4 segments exceed the 32 KiB default; we only discard them
		if err := c.Write(ctx, websocket.MessageText, []byte(MSERequest)); err != nil {
			return errors.New(mask.String(err.Error()))
		}
		for {
			typ, r, err := c.Reader(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return errors.New(mask.String(err.Error()))
			}
			if typ != websocket.MessageText {
				if _, err := io.Copy(io.Discard, r); err != nil && ctx.Err() == nil {
					return errors.New(mask.String(err.Error()))
				}
				continue
			}
			msg, err := io.ReadAll(io.LimitReader(r, maxText+1))
			if err == nil && len(msg) > maxText {
				_, err = io.Copy(io.Discard, r)
				msg = nil
			}
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return errors.New(mask.String(err.Error()))
			}
			if msg == nil {
				continue
			}
			g.Observe(camera, string(msg))
			if _, isErr := guard.ErrorValue(msg); isErr {
				return errUpstream
			}
		}
	}
}
