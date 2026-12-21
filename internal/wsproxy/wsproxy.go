// Package wsproxy proxies the browser's stream WebSocket (GET /api/ws?src=…)
// to go2rtc, charging camera logins to the hub and watching go2rtc's error
// frames for login rejections.
//
// After the handshake the proxy forwards frames unchanged. go2rtc's frames
// all reach the client; it parses their headers only to spot close frames and
// to pass small text frames to the guard. Of the client's data frames only
// {"type":"mse"} requests reach go2rtc (ruling R19: the player is MSE only; a
// WebRTC offer would start a peer connection that outlives the WebSocket and
// the hub's accounting); control frames pass as before.
package wsproxy

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"cctv-viewer/internal/guard"
	"cctv-viewer/internal/hub"
	"cctv-viewer/internal/mask"
)

const (
	maxText          = 4096 // largest text frame passed to the guard
	maxResponseHead  = 8 << 10
	handshakeTimeout = 5 * time.Second
	closeDeadline    = time.Second // after go2rtc's close frame, everything closes by then
)

// Headers never sent upstream. go2rtc rejects a foreign Origin (we check it
// ourselves); the Cookie is our session; compression would hide error frames
// from the sniffer.
var dropHeaders = map[string]bool{
	"Cookie":                   true,
	"Origin":                   true,
	"Authorization":            true,
	"Sec-Websocket-Extensions": true,
}

// DefaultLinger is how long the upstream connection stays open after a
// healthy release (ruling R14), so the hub's holder attaches to go2rtc before
// go2rtc closes the camera source (~50 ms after its last consumer leaves).
const DefaultLinger = 3 * time.Second

// DefaultClientWriteTimeout bounds each write to the browser. A client that
// stops reading (a backgrounded or out-of-range phone) would otherwise block
// the copy for good, and the hub would count it as a viewer, keeping the
// camera connection open. A timed-out write ends the session as if the client
// had left.
const DefaultClientWriteTimeout = 15 * time.Second

// Proxy is the handler New returns. Set its exported fields before serving.
type Proxy struct {
	// Logf receives go2rtc dial/handshake failures (masked). Default: discard.
	Logf func(format string, args ...any)
	// Linger: see DefaultLinger.
	Linger time.Duration
	// ClientWriteTimeout: see DefaultClientWriteTimeout.
	ClientWriteTimeout time.Duration

	upstream     Upstream
	h            *hub.Hub
	g            *guard.Guard
	streamCamera hub.StreamLookup

	mu       sync.Mutex
	sessions map[string]map[*session]struct{} // stream -> sessions being served, lingering ones included
}

// Upstream returns the API address (host:port) of the go2rtc serving stream:
// each camera type has its own go2rtc.
type Upstream func(stream string) string

// Fixed is an Upstream with one go2rtc for every stream.
func Fixed(addr string) Upstream { return func(string) string { return addr } }

// New returns the handler for GET /api/ws?src=<stream>. upstream gives the
// go2rtc to dial for a stream; streamCamera maps each stream to its camera
// id. The handler is a *Proxy.
func New(upstream Upstream, h *hub.Hub, g *guard.Guard, streamCamera hub.StreamLookup) http.Handler {
	return &Proxy{
		Logf:               func(string, ...any) {},
		Linger:             DefaultLinger,
		ClientWriteTimeout: DefaultClientWriteTimeout,
		upstream:           upstream, h: h, g: g, streamCamera: streamCamera,
		sessions: map[string]map[*session]struct{}{},
	}
}

// Drop ends every session of stream that this proxy still serves (ruling
// R24), as unhealthy: no grace holder. hub.Drop reaches only the sessions the
// hub counts; this also reaches an upstream lingering after a healthy release
// (ruling R14), which has left the hub but is still a go2rtc consumer and
// would keep go2rtc's own reconnect loop running.
func (p *Proxy) Drop(stream string) {
	p.mu.Lock()
	var ss []*session
	for s := range p.sessions[stream] {
		ss = append(ss, s)
	}
	p.mu.Unlock()
	for _, s := range ss {
		s.cancel() // marks it cancelled (unhealthy if not yet released) and closes everything
	}
}

func (p *Proxy) track(stream string, s *session) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessions[stream] == nil {
		p.sessions[stream] = map[*session]struct{}{}
	}
	p.sessions[stream][s] = struct{}{}
}

func (p *Proxy) untrack(stream string, s *session) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.sessions[stream], s)
	if len(p.sessions[stream]) == 0 {
		delete(p.sessions, stream)
	}
}

func writeJSON(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
}

// Opts change how one session is served (public viewers).
type Opts struct {
	// Filter, if set, rewrites each mse request before go2rtc sees it; ok
	// false closes the client with code 4400 and forwards nothing.
	Filter func(payload []byte) (out []byte, ok bool)
	// Done, if set, ends the session (unhealthy, no holder) when closed.
	Done <-chan struct{}
	// OnClientGone, if set, runs once when the viewer's side of the tunnel
	// ends, before any linger (ServeWith returns only after it).
	OnClientGone func()
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.ServeWith(w, r, Opts{}) }

// ServeWith serves GET /api/ws?src=<stream> with o.
func (p *Proxy) ServeWith(w http.ResponseWriter, r *http.Request, o Opts) {
	stream := r.URL.Query().Get("src")
	camera, ok := p.streamCamera(stream)
	if !ok {
		writeJSON(w, http.StatusNotFound, "unknown_stream")
		return
	}
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, "bad_origin")
		return
	}
	if !isUpgrade(r) {
		writeJSON(w, http.StatusBadRequest, "websocket_required")
		return
	}

	s := &session{linger: p.Linger, writeTimeout: p.ClientWriteTimeout}
	release, err := p.h.Acquire(stream, camera, s.cancel)
	if err != nil {
		var we *hub.WaitError
		var be *hub.BlockedError
		switch {
		case errors.As(err, &we):
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(we.RetryAfter.Seconds())))))
			writeJSON(w, http.StatusTooManyRequests, "wait")
		case errors.As(err, &be):
			writeJSON(w, http.StatusForbidden, "login_rejected")
		default:
			writeJSON(w, http.StatusInternalServerError, "internal")
		}
		return
	}
	s.release = release
	// Tracked until ServeHTTP returns, which is after any linger (tunnel waits
	// for the upstream to close).
	p.track(stream, s)
	defer p.untrack(stream, s)
	if o.Done != nil {
		served := make(chan struct{})
		defer close(served)
		go func() {
			select {
			case <-o.Done:
				s.cancel()
			case <-served:
			}
		}()
	}

	up, upr, head, err := p.handshake(r, stream, s)
	if err != nil {
		s.end(false)
		s.closeAll()
		switch {
		case s.wasCancelled() && p.h.State(camera, nil).Rejected:
			writeJSON(w, http.StatusForbidden, "login_rejected")
		case s.wasCancelled(): // stream dropped (hub.Drop): already logged by the caller
			writeJSON(w, http.StatusBadGateway, "upstream")
		default:
			p.Logf("stream %s: go2rtc: %s", stream, mask.String(err.Error()))
			writeJSON(w, http.StatusBadGateway, "upstream")
		}
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		s.end(false)
		s.closeAll()
		writeJSON(w, http.StatusInternalServerError, "internal")
		return
	}
	cl, clrw, err := hj.Hijack()
	if err != nil {
		s.end(false)
		s.closeAll()
		return
	}
	if !s.add(cl, true) { // blocked meanwhile
		cl.Close()
		s.end(false)
		s.closeAll()
		return
	}
	_ = cl.SetDeadline(time.Time{}) // the server's timeouts must not cut a live stream
	if _, err := s.writeClient(cl, head); err != nil {
		s.end(false) // nothing was streamed: no holder
		s.closeAll()
		return
	}
	p.tunnel(s, stream, camera, cl, clrw.Reader, up, upr, o.Filter, o.OnClientGone)
}

// handshake dials go2rtc, sends the client's upgrade request (Host set to
// upstream, without dropHeaders) and reads go2rtc's response head. It returns
// the head bytes to forward unchanged and a reader holding any bytes after it.
func (p *Proxy) handshake(r *http.Request, stream string, s *session) (net.Conn, *bufio.Reader, []byte, error) {
	d := net.Dialer{Timeout: handshakeTimeout}
	addr := p.upstream(stream)
	up, err := d.DialContext(r.Context(), "tcp", addr)
	if err != nil {
		return nil, nil, nil, err
	}
	if !s.add(up, false) {
		up.Close()
		return nil, nil, nil, errors.New("cancelled")
	}
	_ = up.SetDeadline(time.Now().Add(handshakeTimeout))

	var b strings.Builder
	fmt.Fprintf(&b, "GET /api/ws?src=%s HTTP/1.1\r\nHost: %s\r\n", url.QueryEscape(stream), addr)
	for k, vs := range r.Header {
		if dropHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		for _, v := range vs {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(up, b.String()); err != nil {
		return nil, nil, nil, err
	}

	br := bufio.NewReader(up)
	var head []byte
	for {
		line, err := br.ReadSlice('\n')
		if err != nil {
			return nil, nil, nil, err
		}
		head = append(head, line...)
		if len(head) > maxResponseHead {
			return nil, nil, nil, errors.New("response head too long")
		}
		if len(strings.TrimRight(string(line), "\r\n")) == 0 {
			break
		}
	}
	status := strings.Fields(string(head))
	if len(status) < 2 || status[1] != "101" {
		first, _, _ := strings.Cut(string(head), "\n")
		return nil, nil, nil, fmt.Errorf("answered %q", strings.TrimSpace(first))
	}
	_ = up.SetDeadline(time.Time{})
	return up, br, head, nil
}

// tunnel copies frames both ways until either side ends. The first side to
// end decides how the hub session is released (ruling R12): healthy only when
// the client ended first and go2rtc sent no error frame. The release happens
// before anything is closed or the client's close frame could reach go2rtc.
//
// After a healthy release (ruling R14) the client side is closed (answering
// its close frame ourselves), while the upstream connection stays open for
// s.linger, read and discarded but still sniffed for error frames, so the
// hub's holder attaches before go2rtc's source closes. After an unhealthy
// release both sides close at once.
//
// Client data frames other than an mse request are dropped (see the package
// comment); the first one is logged per session.
func (p *Proxy) tunnel(s *session, stream, camera string, cl net.Conn, clr *bufio.Reader, up net.Conn, upr *bufio.Reader, filter func([]byte) ([]byte, bool), clientGone func()) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // client -> go2rtc
		defer wg.Done()
		logged := false
		srcEnded, _ := pump(up, clr, nil, func(op byte, payload []byte) verdict {
			switch op {
			case opClose:
				if !s.end(true) {
					return forward
				}
				s.lingerUpstream()
				s.replyClose(cl, payload) // go2rtc must not see the close
				return stop
			case opText, opBinary, opContinuation:
				desc, isMSE := requestType(op, payload)
				if isMSE && filter != nil {
					out, ok := filter(payload)
					if !ok {
						p.Logf("stream %s: refused an mse request with no allowed codec", stream)
						s.end(false)
						s.replyClose(cl, []byte{0x11, 0x30}) // 4400
						return stop
					}
					if writeMaskedText(up, out) != nil {
						return stop
					}
					return skip
				}
				if isMSE {
					return forward
				}
				if !logged {
					logged = true
					p.Logf("stream %s: dropped a client message (%s); only mse requests go to go2rtc", stream, mask.String(desc))
				}
				return skip
			}
			return forward
		}, nil)
		s.end(srcEnded) // a failed read means the client went away
		if clientGone != nil {
			clientGone()
		}
		s.finish()
	}()
	go func() { // go2rtc -> client
		defer wg.Done()
		isErrFrame := false // the frame being forwarded is a go2rtc error
		pump(clientSink{s: s, cl: cl}, upr, &s.frame, func(op byte, payload []byte) verdict {
			isErrFrame = false
			if op == opClose {
				s.end(false)
			}
			if op == opText && payload != nil {
				if _, isErr := guard.ErrorValue(payload); isErr {
					isErrFrame = true
					s.errorSeen()
				}
			}
			return forward
		}, func(op byte, payload []byte) {
			if op == opText && payload != nil {
				// May block the camera, which calls s.cancel on this very
				// goroutine; s.cancel only closes conns, so it cannot deadlock.
				p.g.Observe(camera, string(payload))
			}
			if isErrFrame {
				// go2rtc keeps the WebSocket open after an error, with no
				// source. A session left open would keep the stream "warm"
				// in the hub, so later viewers would skip the login budget
				// while each of them makes go2rtc retry the camera. The
				// client already has the frame; end the session now.
				s.end(false)
				s.closeAll()
			}
			if op == opClose {
				// Teardown must not depend on the close handshake completing.
				time.AfterFunc(closeDeadline, s.closeAll)
			}
		})
		// clientSink swallows write errors, so only go2rtc ends this copy.
		s.end(false)
		s.finish()
	}()
	wg.Wait()
	s.closeAll()
}

// session is one proxied WebSocket's link to the hub.
type session struct {
	release      func(healthy bool) // set before any goroutine starts
	linger       time.Duration
	writeTimeout time.Duration // per write to the client

	frame    sync.Mutex // held while a go2rtc frame is written to the client
	detached bool       // guarded by frame: the client gets no more go2rtc frames

	mu        sync.Mutex
	conns     []net.Conn
	cl        net.Conn
	cancelled bool // the hub blocked the camera or dropped the stream
	sawError  bool // go2rtc sent an error frame
	ended     bool
	healthy   bool
	lingering bool        // upstream is held after a healthy release
	timer     *time.Timer // ends the linger
}

// cancel is the hub's cancel func. It runs synchronously inside hub.Block,
// hub.Drop or Proxy.Drop, possibly on one of this session's own copy
// goroutines, so it only closes.
func (s *session) cancel() {
	s.mu.Lock()
	s.cancelled = true
	s.mu.Unlock()
	s.closeAll()
}

func (s *session) wasCancelled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelled
}

// add registers a conn for closing; false (conn not added) if already cancelled.
func (s *session) add(c net.Conn, client bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelled {
		return false
	}
	s.conns = append(s.conns, c)
	if client {
		s.cl = c
	}
	return true
}

// errorSeen records a go2rtc error frame; a lingering upstream is closed at
// once, since go2rtc's source is not open.
//
// Known, bounded cost: when an error ends a linger, the healthy release has
// already started the hub's holder. Its consumer arrival makes go2rtc try the
// camera once more (2 logins, facts §2) without a budget charge. The holder
// then gets the error frame and ends, which clears the hub's holding state,
// so this happens at most once per healthy release.
func (s *session) errorSeen() {
	s.mu.Lock()
	s.sawError = true
	lingering := s.lingering
	s.mu.Unlock()
	if lingering {
		s.closeAll()
	}
}

// end releases the hub session; only the first call decides. It reports the
// decision (healthy or not), whichever call made it.
func (s *session) end(clientFirst bool) (healthy bool) {
	s.mu.Lock()
	decided := !s.ended
	if decided {
		s.ended = true
		s.healthy = clientFirst && !s.sawError && !s.cancelled
	}
	healthy = s.healthy
	s.mu.Unlock()
	if decided {
		s.release(healthy) // outside s.mu: release takes the hub's lock
	}
	return healthy
}

// lingerUpstream schedules the upstream close after a healthy release (once).
// After an unhealthy one, or if go2rtc has meanwhile reported an error or
// the camera was blocked, everything closes now.
func (s *session) lingerUpstream() {
	s.mu.Lock()
	if !s.ended || !s.healthy || s.sawError || s.cancelled {
		s.mu.Unlock()
		s.closeAll()
		return
	}
	if !s.lingering {
		s.lingering = true
		s.timer = time.AfterFunc(s.linger, s.closeAll)
	}
	s.mu.Unlock()
}

// finish runs when a copy direction stops, after end: it closes the client
// side and lets the upstream linger or close (see lingerUpstream).
func (s *session) finish() {
	s.lingerUpstream()
	s.mu.Lock()
	cl := s.cl
	s.mu.Unlock()
	if cl != nil {
		cl.Close()
	}
}

func (s *session) closeAll() {
	s.mu.Lock()
	cs := s.conns
	t := s.timer
	s.mu.Unlock()
	if t != nil {
		t.Stop()
	}
	for _, c := range cs {
		c.Close()
	}
}

// replyClose answers the client's close frame (echoing its status code) in
// go2rtc's place and stops forwarding go2rtc's frames to the client.
// closePayload is the unmasked payload of the client's close frame.
func (s *session) replyClose(cl net.Conn, closePayload []byte) {
	s.frame.Lock()
	defer s.frame.Unlock()
	if s.detached {
		return
	}
	s.detached = true
	reply := []byte{0x80 | opClose, 0}
	if len(closePayload) >= 2 {
		reply = append(reply, closePayload[:2]...)
		reply[1] = 2
	}
	_, _ = s.writeClient(cl, reply)
}

// writeClient writes to the client within s.writeTimeout, so a client that
// stops reading cannot block a copy for good.
func (s *session) writeClient(cl net.Conn, p []byte) (int, error) {
	_ = cl.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	return cl.Write(p)
}

// clientSink writes go2rtc's frames to the client. pump holds s.frame around
// each frame. Once the client is detached or a write fails, frames are
// discarded rather than ending the copy, so the upstream can linger. A write
// that times out (a client that stopped reading) counts as the client having
// gone away: healthy end, linger, holder, grace.
type clientSink struct {
	s  *session
	cl net.Conn
}

func (k clientSink) Write(p []byte) (int, error) {
	if k.s.detached {
		return len(p), nil
	}
	if _, err := k.s.writeClient(k.cl, p); err != nil {
		k.s.detached = true // the client went away first
		k.s.end(true)
		k.s.finish()
	}
	return len(p), nil
}

func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true // not a browser; go2rtc accepts a missing Origin too
	}
	u, err := url.Parse(o)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func isUpgrade(r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), "upgrade") {
				return true
			}
		}
	}
	return false
}

const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
)

// requestType describes a client data frame for the log and reports whether
// it is an mse request: a whole text message of at most maxText bytes (so
// pump passes its payload) whose JSON type is "mse". go2rtc decodes binary
// messages as JSON too, so a binary frame is never let through; nor is a
// fragment.
func requestType(op byte, payload []byte) (desc string, isMSE bool) {
	switch {
	case op == opBinary:
		return "binary", false
	case op == opContinuation || payload == nil:
		return "fragmented, compressed or over 4 KiB", false
	}
	var m struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(payload, &m) != nil {
		return "not JSON", false
	}
	if m.Type == "mse" {
		return "mse", true
	}
	const maxDesc = 64
	t := m.Type
	if len(t) > maxDesc {
		t = t[:maxDesc] + "…"
	}
	return "type " + strconv.Quote(t), false
}

// verdict is what pump does with a frame.
type verdict int

const (
	forward verdict = iota
	skip            // drop this frame and go on
	stop            // drop this frame and stop (errDropped)
)

var (
	errFrame   = errors.New("bad websocket frame")
	errDropped = errors.New("frame dropped")
)

// writerOnly hides io.ReaderFrom so io.CopyBuffer uses our buffer.
type writerOnly struct{ io.Writer }

// failWriter records whether a write failed.
type failWriter struct {
	w      io.Writer
	failed bool
}

func (f *failWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err != nil {
		f.failed = true
	}
	return n, err
}

// pump copies WebSocket frames from src to dst byte for byte until either
// fails. If lk is not nil it is held while each frame is written.
//
// before runs before a frame is forwarded and decides what happens to it:
// forward, skip (read and discarded) or stop (not forwarded; pump returns
// errDropped). after runs once a frame has been forwarded. Both get the
// opcode and the frame's unmasked payload, which is nil except for an
// unfragmented, uncompressed text frame of at most maxText bytes and for a
// close frame. The payload slice is reused after the call. Other payloads
// stream through a fixed buffer. srcEnded reports whether reading src
// (rather than writing dst) stopped the copy.
func pump(dst io.Writer, src *bufio.Reader, lk sync.Locker, before func(op byte, payload []byte) verdict, after func(op byte, payload []byte)) (srcEnded bool, err error) {
	var hdr [14]byte
	var raw [maxText]byte   // payload bytes as received
	var plain [maxText]byte // unmasked copy of a masked payload
	buf := make([]byte, 32<<10)
	fw := &failWriter{w: dst}
	for {
		if _, err := io.ReadFull(src, hdr[:2]); err != nil {
			return true, err
		}
		n := 2
		var length uint64
		switch l := hdr[1] & 0x7f; l {
		case 126:
			if _, err := io.ReadFull(src, hdr[2:4]); err != nil {
				return true, err
			}
			length, n = uint64(binary.BigEndian.Uint16(hdr[2:4])), 4
		case 127:
			if _, err := io.ReadFull(src, hdr[2:10]); err != nil {
				return true, err
			}
			length, n = binary.BigEndian.Uint64(hdr[2:10]), 10
			if length > math.MaxInt64 {
				return true, errFrame
			}
		default:
			length = uint64(l)
		}
		masked := hdr[1]&0x80 != 0
		var key []byte
		if masked {
			if _, err := io.ReadFull(src, hdr[n:n+4]); err != nil {
				return true, err
			}
			key = hdr[n : n+4]
			n += 4
		}
		op := hdr[0] & 0x0f
		fin := hdr[0]&0x80 != 0
		rsv := hdr[0] & 0x70

		var body, payload []byte // body: bytes to forward; payload: for the hooks
		if (op == opText && fin && rsv == 0 && length <= maxText) || (op == opClose && length <= 125) {
			body = raw[:length]
			if _, err := io.ReadFull(src, body); err != nil {
				return true, err
			}
			payload = body
			if masked {
				payload = plain[:length]
				for i := range payload {
					payload[i] = body[i] ^ key[i%4]
				}
			}
		}
		v := forward
		if before != nil {
			v = before(op, payload)
		}
		switch v {
		case stop:
			return true, errDropped
		case skip:
			if body == nil {
				if _, err := io.CopyN(io.Discard, src, int64(length)); err != nil {
					return true, err
				}
			}
			continue
		}
		if srcEnded, err := writeFrame(fw, src, lk, hdr[:n], body, length, buf); err != nil {
			return srcEnded, err
		}
		if after != nil {
			after(op, payload)
		}
	}
}

// writeFrame writes one frame: its header, then either body (already read)
// or length bytes streamed from src.
func writeFrame(fw *failWriter, src io.Reader, lk sync.Locker, hdr, body []byte, length uint64, buf []byte) (srcEnded bool, err error) {
	if lk != nil {
		lk.Lock()
		defer lk.Unlock()
	}
	if _, err := fw.Write(hdr); err != nil {
		return false, err
	}
	if body != nil {
		_, err := fw.Write(body)
		return false, err
	}
	if length == 0 {
		return false, nil
	}
	copied, err := io.CopyBuffer(writerOnly{fw}, io.LimitReader(src, int64(length)), buf)
	if err != nil {
		return !fw.failed, err
	}
	if uint64(copied) < length {
		return true, io.ErrUnexpectedEOF
	}
	return false, nil
}
