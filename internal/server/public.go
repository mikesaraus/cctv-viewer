package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"sync"
	"time"

	"cctv-viewer/internal/config"
	"cctv-viewer/internal/groups"
	"cctv-viewer/internal/live"
	"cctv-viewer/internal/wsproxy"
)

// PublicStreams serves one stream WebSocket with options: the stream proxy
// (*wsproxy.Proxy) in production.
type PublicStreams interface {
	ServeWith(w http.ResponseWriter, r *http.Request, o wsproxy.Opts)
}

// publicView is GET /api/public: the public group's name, grid size and
// active cameras, the same fields as /api/cameras (no address, no secret).
type publicView struct {
	Name    string        `json:"name"`
	Layout  groups.Layout `json:"layout"`
	Cameras []Camera      `json:"cameras"`
	// Full: the asking viewer's next stream would be refused for the viewer
	// limit (?v=<viewer id>; without it, a new viewer's). The page then says
	// "Too many viewers"; another refusal is not that.
	Full bool `json:"full"`
}

// recheck is how often an open public socket checks that its stream is
// still in the public view.
const recheck = time.Second

// perViewerMax is the most public sockets one viewer id may hold: a 16-tile
// page, full screen and a few reconnects overlapping, so one client can't
// take every socket of the publicMax × 16 total.
const perViewerMax = 20

var viewerID = regexp.MustCompile(`^[a-z0-9]{16,64}$`)

// public serves /api/public and /api/public/ws without a login. Viewers are
// counted by the viewer id each public page makes (not by socket, not by
// IP: clients of a shared hotspot may share one NAT address).
type public struct {
	d       Deps
	key     []byte // names public ids and streams; new each start
	mu      sync.Mutex
	viewers map[string]int // viewer id -> open sockets
	total   int
	log     *pubLog

	// The public-stream map, cached for the once-a-second check of every
	// open public socket; rebuilt when the layouts or the running cameras
	// change.
	cacheMu   sync.Mutex
	cacheVer  uint64
	cacheSnap *live.Snapshot
	cacheReal map[string]string // nil: no public view
	builds    int               // for tests
}

func newPublic(d Deps) *public {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("public: no randomness: " + err.Error())
	}
	return &public{d: d, key: key, viewers: map[string]int{}, log: newPubLog(d.Logf)}
}

// opaque is the public name of a camera id or stream: the page never learns
// real ids or stream names (a V380's are named after its device number, its
// V380 cloud id). Stable while the gateway runs.
func (p *public) opaque(kind, name string) string {
	m := hmac.New(sha256.New, p.key)
	m.Write([]byte(kind + "\x00" + name))
	return "p" + hex.EncodeToString(m.Sum(nil))[:20]
}

// current returns the public group and its visible cameras, if any.
func (p *public) current() (groups.Group, []Camera, groups.Data, bool) {
	data := p.d.Groups.Get()
	g, ok := data.PublicGroup()
	if !ok {
		return g, nil, data, false
	}
	active := p.d.Live.Current().Active
	byID := map[string]int{}
	for i, c := range active {
		byID[c.ID] = i
	}
	cams := []Camera{}
	for _, id := range groups.Visible(g, func(id string) bool { _, ok := byID[id]; return ok }) {
		cams = append(cams, p.d.cameraView(active[byID[id]]))
	}
	return g, cams, data, true
}

// publicCams is the public group's cameras as the page sees them (opaque
// id, grid and full).
func (p *public) publicCams() (groups.Group, []Camera, groups.Data, bool) {
	g, cams, data, ok := p.current()
	if !ok {
		return g, nil, data, false
	}
	out := make([]Camera, len(cams))
	for i, c := range cams {
		c.ID, c.Grid, c.Full = p.opaque("camera", c.ID), p.opaque("stream", c.Grid), p.opaque("stream", c.Full)
		out[i] = c
	}
	return g, out, data, true
}

func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

func (p *public) list(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	g, cams, data, ok := p.publicCams()
	if !ok {
		writeError(w, http.StatusNotFound, "no_public_view")
		return
	}
	writeJSONBody(w, http.StatusOK, publicView{Name: g.Name, Layout: g.Layout, Cameras: cams, Full: p.full(listViewer(r), data.PublicMax)})
}

// listViewer is the asking page's viewer id, if it sent a valid one.
func listViewer(r *http.Request) string {
	if v := r.URL.Query().Get("v"); viewerID.MatchString(v) {
		return v
	}
	return ""
}

// realStream maps a public stream name to the real stream, if that stream
// belongs to a camera in the public view now.
func (p *public) realStream(public string) (string, bool) {
	// Read the version before the data: a write in between makes the next
	// call rebuild, never keeps stale data.
	ver, snap := p.d.Groups.Version(), p.d.Live.Current()
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if p.builds == 0 || ver != p.cacheVer || snap != p.cacheSnap {
		p.cacheReal, p.cacheVer, p.cacheSnap = p.streamMap(snap), ver, snap
		p.builds++
	}
	s, ok := p.cacheReal[public]
	return s, ok
}

// streamMap is the public stream name -> real stream of every camera in the
// public view; nil when there is none.
func (p *public) streamMap(snap *live.Snapshot) map[string]string {
	g, ok := p.d.Groups.Get().PublicGroup()
	if !ok {
		return nil
	}
	byID := map[string]config.Camera{}
	for _, c := range snap.Active {
		byID[c.ID] = c
	}
	real := map[string]string{}
	for _, id := range groups.Visible(g, func(id string) bool { _, ok := byID[id]; return ok }) {
		for _, s := range []string{byID[id].GridStream(), byID[id].FullStream()} {
			real[p.opaque("stream", s)] = s
		}
	}
	return real
}

// admit counts a socket for viewer, or reports false if the cap is reached.
func (p *public) admit(viewer string, max int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.refuses(viewer, max) {
		return false
	}
	p.viewers[viewer]++
	p.total++
	return true
}

// full reports whether viewer's next stream would be refused now ("" asks
// for a new viewer).
func (p *public) full(viewer string, max int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refuses(viewer, max)
}

// refuses is admit's test; p.mu is held.
func (p *public) refuses(viewer string, max int) bool {
	return (p.viewers[viewer] == 0 && len(p.viewers) >= max) || p.viewers[viewer] >= perViewerMax || p.total >= max*16
}

// viewersGet: GET /api/public/viewers (session) {"viewers"}: how many
// viewers have a public stream open now.
func (p *public) viewersGet(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	n := len(p.viewers)
	p.mu.Unlock()
	noStore(w)
	writeJSONBody(w, http.StatusOK, struct {
		Viewers int `json:"viewers"`
	}{n})
}

func (p *public) leave(viewer string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.total--
	if p.viewers[viewer]--; p.viewers[viewer] <= 0 {
		delete(p.viewers, viewer)
	}
}

func (p *public) ws(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	_, _, data, ok := p.current()
	if !ok {
		writeError(w, http.StatusNotFound, "no_public_view")
		return
	}
	viewer, src := r.URL.Query().Get("v"), r.URL.Query().Get("src")
	if !viewerID.MatchString(viewer) {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	stream, ok := p.realStream(src)
	if !ok {
		p.log.add(pubNotPublic)
		writeError(w, http.StatusForbidden, "not_public")
		return
	}
	if !p.admit(viewer, data.PublicMax) {
		p.log.add(pubBusy)
		w.Header().Set("Retry-After", "10")
		writeError(w, http.StatusTooManyRequests, "busy")
		return
	}
	// The slot is freed when the viewer's side closes, not when the proxy's
	// linger ends a few seconds later.
	p.log.add(pubOpened)
	var once sync.Once
	leave := func() { once.Do(func() { p.leave(viewer) }) }
	defer leave()

	done := make(chan struct{})
	served := make(chan struct{})
	defer close(served)
	go func() { // revoke: the stream left the public view
		t := time.NewTicker(recheck)
		defer t.Stop()
		for {
			select {
			case <-served:
				return
			case <-t.C:
				if s, ok := p.realStream(src); !ok || s != stream {
					close(done)
					return
				}
			}
		}
	}()
	// The proxy gets the real stream name; the page only ever had the public one.
	r2 := r.Clone(r.Context())
	q := r2.URL.Query()
	q.Set("src", stream)
	q.Del("v")
	r2.URL.RawQuery = q.Encode()
	p.d.PublicWS.ServeWith(w, r2, wsproxy.Opts{Filter: wsproxy.VideoOnly, Done: done, OnClientGone: leave})
}
