package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cctv-viewer/internal/wsproxy"
)

// fakePublicWS stands in for the stream proxy: it reports each session and
// holds it open until Done is closed or the request ends.
type fakePublicWS struct {
	started chan string // src of each session that reached the proxy
	// gone: the viewer's side of one session closed (the proxy lingers on);
	// the fake closes the sent channel once OnClientGone has returned.
	gone chan chan struct{}
}

func (p *fakePublicWS) ServeWith(w http.ResponseWriter, r *http.Request, o wsproxy.Opts) {
	if o.Filter == nil {
		panic("public session without a filter")
	}
	select {
	case p.started <- r.URL.Query().Get("src"):
	case <-r.Context().Done():
		return
	}
	select {
	case <-o.Done:
		w.Write([]byte("revoked"))
	case <-r.Context().Done():
	case left := <-p.gone:
		if o.OnClientGone != nil {
			o.OnClientGone()
		}
		close(left)
		<-r.Context().Done() // lingering
	}
}

const viewerA, viewerB = "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"

// publicGroup makes a group of cams and makes it public with cap max.
func publicGroup(t *testing.T, f *fixture, name string, cams string, max int) {
	t.Helper()
	if rec := f.send(t, opt{}, "POST", "/api/groups", `{"name":"`+name+`","cameras":[`+cams+`],"layout":4}`); rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	id := strings.ToLower(name)
	if rec := f.send(t, opt{}, "POST", "/api/groups/public", `{"id":"`+id+`","publicMax":`+itoa(max)+`}`); rec.Code != 200 {
		t.Fatalf("public: %d %s", rec.Code, rec.Body)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

type pubResp struct {
	Name    string `json:"name"`
	Layout  any    `json:"layout"`
	Cameras []Camera
	Full    bool `json:"full"`
}

func getPublic(t *testing.T, f *fixture) (*httptest.ResponseRecorder, pubResp) {
	t.Helper()
	rec := f.send(t, opt{noCookie: true, from: "10.0.32.9:1"}, "GET", "/api/public", "")
	var v pubResp
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return rec, v
}

// openWS starts a public socket in the background; cancel ends it.
func openWS(t *testing.T, f *fixture, src, viewer string) (rec *httptest.ResponseRecorder, done chan struct{}, cancel func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/api/public/ws?src="+src+"&v="+viewer, nil).WithContext(ctx)
	req.RemoteAddr = "10.0.32.9:1"
	rec = httptest.NewRecorder()
	done = make(chan struct{})
	go func() { f.h.ServeHTTP(rec, req); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return rec, done, cancel
}

func TestPublicNoViewIs404(t *testing.T) {
	f := newFixture(t)
	rec, _ := getPublic(t, f)
	if rec.Code != 404 || errBody(t, rec)["error"] != "no_public_view" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestPublicListsOnlyTheGroupWithoutSecrets(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"v380-152"`, 10)
	rec, v := getPublic(t, f)
	if rec.Code != 200 || v.Name != "Store" || v.Layout != float64(4) || len(v.Cameras) != 1 || v.Cameras[0].Label != "V380 12345678" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, bad := range []string{"192.168.", "\"device\"", "address", tcPass, v3Pass} {
		if strings.Contains(body, bad) {
			t.Errorf("public list shows %q: %s", bad, body)
		}
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("headers %v", rec.Header())
	}
}

func TestPublicSkipsCamerasSwitchedOff(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"v380-152","tc70"`, 10)
	if rec := f.send(t, opt{}, "POST", "/api/settings/cameras/tc70/enabled", `{"enabled":false}`); rec.Code != 200 {
		t.Fatalf("switch off: %d %s", rec.Code, rec.Body)
	}
	f.send(t, opt{}, "POST", "/api/settings/apply", "{}")
	if _, v := getPublic(t, f); len(v.Cameras) != 1 || v.Cameras[0].Label != "V380 12345678" {
		t.Fatalf("got %+v", v.Cameras)
	}
}

func TestPublicIgnoresCookies(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 10)
	rec := f.send(t, opt{}, "GET", "/api/public", "") // with the session cookie
	if rec.Code != 200 || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
}

func TestPublicWSRejectsOtherStreams(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 10)
	_, v := getPublic(t, f)
	other := ""
	for _, c := range func() []Camera { _, all := getAll(t, f); return all }() {
		if c.ID == "v380-152" {
			other = c.Grid
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/public/ws?src="+other+"&v="+viewerA, nil)
	f.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("other stream: %d", rec.Code)
	}
	_ = v
}

func getAll(t *testing.T, f *fixture) (*httptest.ResponseRecorder, []Camera) {
	t.Helper()
	rec := f.send(t, opt{}, "GET", "/api/cameras", "")
	var cams []Camera
	if err := json.Unmarshal(rec.Body.Bytes(), &cams); err != nil {
		t.Fatal(err)
	}
	return rec, cams
}

func TestPublicWSViewerIDRequired(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 10)
	_, v := getPublic(t, f)
	for _, q := range []string{"", "&v=short", "&v=" + strings.Repeat("A", 20), "&v=" + strings.Repeat("a", 65)} {
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/ws?src="+v.Cameras[0].Grid+q, nil))
		if rec.Code != 400 {
			t.Errorf("%q: %d", q, rec.Code)
		}
	}
}

func TestPublicWSNoViewIs404(t *testing.T) {
	f := newFixture(t)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/ws?src=tc70&v="+viewerA, nil))
	if rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
}

func TestPublicWSCapCountsViewersNotSockets(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70","v380-152"`, 1)
	_, v := getPublic(t, f)
	openWS(t, f, v.Cameras[0].Grid, viewerA)
	<-f.pub.started
	openWS(t, f, v.Cameras[1].Grid, viewerA) // same viewer, second tile
	<-f.pub.started
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/ws?src="+v.Cameras[0].Grid+"&v="+viewerB, nil))
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "10" || errBody(t, rec)["error"] != "busy" {
		t.Fatalf("second viewer: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
}

func TestPublicWSFreesTheSlotWhenTheViewerLeaves(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 1)
	_, v := getPublic(t, f)
	_, done, cancel := openWS(t, f, v.Cameras[0].Grid, viewerA)
	<-f.pub.started
	cancel()
	<-done
	openWS(t, f, v.Cameras[0].Grid, viewerB)
	select {
	case <-f.pub.started:
	case <-time.After(2 * time.Second):
		t.Fatal("a new viewer could not get the freed slot")
	}
}

func TestPublicRevokedWithin5s(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 10)
	_, v := getPublic(t, f)
	rec, done, _ := openWS(t, f, v.Cameras[0].Grid, viewerA)
	<-f.pub.started
	publicGroup(t, f, "Back", `"v380-152"`, 10) // another group becomes public
	select {
	case <-done:
		if !strings.Contains(rec.Body.String(), "revoked") {
			t.Fatalf("ended without revoke: %s", rec.Body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("public socket still open 5 s after its camera left the public view")
	}
}

func TestSettingsStillNeedLogin(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 10)
	for _, p := range []string{"/api/settings/cameras", "/api/cameras", "/api/groups"} {
		if rec := f.send(t, opt{noCookie: true}, "GET", p, ""); rec.Code != 401 {
			t.Errorf("%s without login: %d", p, rec.Code)
		}
	}
}

// The public page must not learn camera ids or stream names: a V380's id and
// stream are named after its device number (its V380 cloud id).
func TestPublicHidesCameraIDsAndStreamNames(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"v380-152","tc70"`, 10)
	rec, v := getPublic(t, f)
	if rec.Code != 200 || len(v.Cameras) != 2 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	_, all := getAll(t, f)
	real := map[string]string{} // real grid stream -> camera id
	body := rec.Body.String()
	for _, c := range all {
		real[c.Grid] = c.ID
		for _, bad := range []string{`"` + c.ID + `"`, `"` + c.Grid + `"`, `"` + c.Full + `"`} {
			if strings.Contains(body, bad) {
				t.Errorf("public list shows %s: %s", bad, body)
			}
		}
	}
	// the public name of a stream reaches the proxy as the real one
	openWS(t, f, v.Cameras[0].Grid, viewerA)
	if got := <-f.pub.started; real[got] == "" {
		t.Errorf("proxy got %q, not a real stream", got)
	}
	// the real name itself is refused
	for g := range real {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/ws?src="+g+"&v="+viewerB, nil).WithContext(ctx))
		cancel()
		if rec.Code != 403 {
			t.Errorf("real stream %s: %d", g, rec.Code)
		}
	}
}

// One viewer id can't take every public socket: it gets at most
// perViewerMax, so other viewers still get in.
func TestPublicCapsSocketsPerViewer(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 2)
	_, v := getPublic(t, f)
	for i := 0; i < perViewerMax; i++ {
		openWS(t, f, v.Cameras[0].Grid, viewerA)
		<-f.pub.started
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public/ws?src="+v.Cameras[0].Grid+"&v="+viewerA, nil).WithContext(ctx))
	if rec.Code != 429 {
		t.Fatalf("viewer's socket %d: %d", perViewerMax+1, rec.Code)
	}
	openWS(t, f, v.Cameras[0].Grid, viewerB)
	select {
	case <-f.pub.started:
	case <-time.After(2 * time.Second):
		t.Fatal("a second viewer was locked out")
	}
}

func TestPublicWSFreesTheSlotBeforeTheLinger(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 1)
	_, v := getPublic(t, f)
	openWS(t, f, v.Cameras[0].Grid, viewerA)
	<-f.pub.started
	left := make(chan struct{})
	f.pub.gone <- left // viewer A closed; its session still lingers
	<-left             // the server has heard (it runs on A's request, not this one)
	rec, _, _ := openWS(t, f, v.Cameras[0].Grid, viewerB)
	select {
	case <-f.pub.started:
	case <-time.After(2 * time.Second):
		t.Fatalf("the slot stayed taken while the proxy lingered: viewer B got %d %s", rec.Code, rec.Body)
	}
}

// full tells the page whether a refused stream was the viewer limit.
func TestPublicListSaysWhenTheViewerLimitIsReached(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 1)
	if _, v := getPublic(t, f); v.Full {
		t.Fatal("full with no viewers")
	}
	_, v := getPublic(t, f)
	openWS(t, f, v.Cameras[0].Grid, viewerA)
	<-f.pub.started
	if _, v := getPublic(t, f); !v.Full {
		t.Fatal("not full with the one allowed viewer watching")
	}
	// Asked by a viewer: full means that viewer's next stream would be refused.
	if v := getPublicAs(t, f, viewerA); v.Full {
		t.Fatal("full for the viewer already watching (their next tile is admitted)")
	}
	if v := getPublicAs(t, f, viewerB); !v.Full {
		t.Fatal("not full for a second viewer")
	}
}

func getPublicAs(t *testing.T, f *fixture, viewer string) pubResp {
	t.Helper()
	rec := f.send(t, opt{noCookie: true, from: "10.0.32.9:1"}, "GET", "/api/public?v="+viewer, "")
	var v pubResp
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
	}
	return v
}

func TestPublicWSLogsOpensAndRefusals(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 1)
	_, v := getPublic(t, f)
	openWS(t, f, v.Cameras[0].Grid, viewerA)
	<-f.pub.started
	if got := f.logs.all(); !strings.Contains(got, "public: 1 stream opened, 0 refused (viewer limit), 0 refused (not public)") {
		t.Fatalf("log %q", got)
	}
	if strings.Contains(f.logs.all(), viewerA) {
		t.Fatal("the log names the viewer")
	}
}

func TestPublicStreamMapIsRebuiltOnlyOnAChange(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 1)
	p := newPublic(Deps{Live: f.live, Groups: f.groups, Hub: f.hub})
	src := p.opaque("stream", "tc70")
	for range 50 {
		if s, ok := p.realStream(src); !ok || s != "tc70" {
			t.Fatalf("realStream = %q %v", s, ok)
		}
	}
	if p.builds != 1 {
		t.Fatalf("built %d times for 50 checks with no change", p.builds)
	}
	f.groups.Create("Back", []string{"v380-152"}, 1, func(string) bool { return true })
	p.realStream(src)
	if p.builds != 2 {
		t.Fatalf("a layout change did not rebuild (builds %d)", p.builds)
	}
}

// The signed-in page shows how many viewers are watching the public view:
// distinct viewer ids with an open stream, not sockets.
func TestPublicViewersCountsViewersNotSockets(t *testing.T) {
	f := newFixture(t)
	publicGroup(t, f, "Store", `"tc70"`, 5)
	_, v := getPublic(t, f)
	count := func() int {
		t.Helper()
		rec := f.send(t, opt{}, "GET", "/api/public/viewers", "")
		var b struct{ Viewers int }
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &b) != nil {
			t.Fatalf("GET: %d %s", rec.Code, rec.Body)
		}
		return b.Viewers
	}
	if n := count(); n != 0 {
		t.Fatalf("nobody watching: %d", n)
	}
	openWS(t, f, v.Cameras[0].Grid, viewerA)
	<-f.pub.started
	openWS(t, f, v.Cameras[0].Full, viewerA) // the same tab, a second stream
	<-f.pub.started
	_, doneB, closeB := openWS(t, f, v.Cameras[0].Grid, viewerB)
	<-f.pub.started
	if n := count(); n != 2 {
		t.Fatalf("two viewers: %d", n)
	}
	closeB() // viewer B leaves
	<-doneB
	if n := count(); n != 1 {
		t.Fatalf("after viewer B left: %d", n)
	}
}

func TestPublicViewersNeedsASession(t *testing.T) {
	f := newFixture(t)
	if rec := f.send(t, opt{noCookie: true}, "GET", "/api/public/viewers", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d", rec.Code)
	}
}
