// Package guard spots go2rtc's "camera rejected our login" error and blocks
// the camera, so a wrong password or a Tapo lockout does not keep costing
// camera logins.
//
// go2rtc logs nothing about a 401 at its default level; the reliable signal is
// the text frame {"type":"error","value":"…"} it sends down the stream
// WebSocket (docs/notes/go2rtc-facts.md §2).
package guard

import (
	"encoding/json"
	"strings"
	"time"

	"cctv-viewer/internal/hub"
)

// BlockFor is how long a camera is refused after a login rejection.
const BlockFor = 10 * time.Minute

// Fragments of go2rtc's error text that mean the camera refused our login.
// Only fragments are matched: go2rtc replaces any word equal to a secret with
// "***" (e.g. "wrong user/pass" became "*** user/pass" with password "wrong").
var authFragments = []string{
	"user/pass",                  // RTSP 401: wrong login
	"wrong response on DESCRIBE", // RTSP 403 (Tapo lockout) or other non-200/401
	"login rejected by camera",   // V380Decoder (patch 0003) gave up on a refused login
}

// matchAuth returns the fragment of v that marks a login failure.
func matchAuth(v string) (string, bool) {
	for _, f := range authFragments {
		if strings.Contains(v, f) {
			return f, true
		}
	}
	return "", false
}

// IsAuthFailure reports whether a go2rtc WebSocket error value means the
// camera rejected the login.
func IsAuthFailure(errValue string) bool {
	_, ok := matchAuth(errValue)
	return ok
}

// ErrorValue parses a go2rtc text frame {"type":"error","value":"…"}. ok is
// false for any other frame.
func ErrorValue(textFrame []byte) (value string, ok bool) {
	var m struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	}
	if json.Unmarshal(textFrame, &m) != nil || m.Type != "error" {
		return "", false
	}
	return m.Value, true
}

// Guard blocks cameras whose login go2rtc reports as rejected.
type Guard struct {
	h    *hub.Hub
	logf func(format string, args ...any)
}

func New(h *hub.Hub, logf func(format string, args ...any)) *Guard {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Guard{h: h, logf: logf}
}

// Observe inspects one text frame go2rtc sent for camera. On a login failure
// it blocks the camera for BlockFor, which cancels the camera's live sessions
// (possibly the caller's own: Block calls the cancel funcs synchronously, so
// they must not wait for the caller) and stops its holders.
func (g *Guard) Observe(camera, textFrame string) {
	v, ok := ErrorValue([]byte(textFrame))
	if !ok {
		return
	}
	frag, ok := matchAuth(v)
	if !ok {
		return
	}
	g.logf("login rejected: %s (%s)", camera, frag)
	g.h.Block(camera, BlockFor)
}
