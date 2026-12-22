package server

import (
	"cctv-viewer/internal/groups"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"cctv-viewer/internal/auth"
	"cctv-viewer/internal/budget"
	"cctv-viewer/internal/config"
	"cctv-viewer/internal/go2rtcconf"
	"cctv-viewer/internal/hub"
	"cctv-viewer/internal/live"
	"cctv-viewer/internal/reach"
	"cctv-viewer/internal/secrets"
	"cctv-viewer/internal/site"
)

const conf = `tc70      tapo  192.168.20.189  "TC70"
v380-152  v380  192.168.20.152  "V380 12345678"  device=12345678
`

// bcrypt is slow under -race: hash once for all tests.
var pageHash = sync.OnceValues(func() (string, error) { return auth.HashPassword("test-page-pw") })

const indexHTML = `<!doctype html><meta name="apple-mobile-web-app-title" content="CCTV Viewer" /><title>CCTV Viewer</title><script type="module" crossorigin src="/assets/index-Test123.js"></script>`

// Fixture logins are built by concatenation so no KEY=value secret pattern
// appears in the source.
const (
	tcUser = "tc-user-value"
	tcPass = "tc-pass-value"
	v3Pass = "v380-pass-value"
)

func kv(prefix, key, v string) string { return prefix + key + "=" + v + "\n" }

type fakeEngine struct {
	mu  sync.Mutex
	err error
	n   int
}

func (e *fakeEngine) Restart(env []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.n++
	return e.err
}

func (e *fakeEngine) fail(err error) { e.mu.Lock(); e.err = err; e.mu.Unlock() }

type fixture struct {
	h      http.Handler
	eng    *fakeEngine
	live   *live.Manager
	auth   *auth.Auth
	hub    *hub.Hub
	groups *groups.Store
	site   *site.Store
	pub    *fakePublicWS
	clock  *time.Time
	cookie *http.Cookie
	logs   *logLines
}

// logLines collects what the server logs.
type logLines struct {
	mu sync.Mutex
	l  []string
}

func (l *logLines) logf(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.l = append(l.l, fmt.Sprintf(f, a...))
}

func (l *logLines) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.l, "\n")
}

func newFixture(t *testing.T, setDeps ...func(*Deps)) *fixture {
	t.Helper()
	clock := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	hash, err := pageHash()
	if err != nil {
		t.Fatal(err)
	}
	a, err := auth.New(hash, []byte(strings.Repeat("k", 32)), nil, now)
	if err != nil {
		t.Fatal(err)
	}
	h := hub.New(budget.New(20*time.Second, 10*time.Minute, 6, now), nil, time.Minute, now)
	rm := reach.New(map[string]string{"tc70": "192.0.2.1:2020", "v380-152": "192.0.2.2:8800"}, time.Hour, time.Second,
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr == "192.0.2.2:8800" {
				return nil, syscall.ECONNREFUSED
			}
			c1, c2 := net.Pipe()
			c2.Close()
			return c1, nil
		})
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { rm.Run(ctx); close(stopped) }()
	t.Cleanup(func() { cancel(); <-stopped })
	for deadline := time.Now().Add(2 * time.Second); rm.Get("tc70") == "unknown" || rm.Get("v380-152") == "unknown"; {
		if time.Now().After(deadline) {
			t.Fatal("reach probe did not run")
		}
		time.Sleep(5 * time.Millisecond)
	}
	dir := t.TempDir()
	confPath, secPath := filepath.Join(dir, "cameras.conf"), filepath.Join(dir, "secrets.env")
	secText := kv("TC70", "_USER", tcUser) + kv("TC70", "_PASS", tcPass) + kv("V380_152", "_PASS", v3Pass)
	for p, c := range map[string]string{confPath: conf, secPath: secText} {
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cams, err := config.Load(confPath)
	if err != nil {
		t.Fatal(err)
	}
	sec, err := secrets.Load(secPath)
	if err != nil {
		t.Fatal(err)
	}
	opts := map[string]go2rtcconf.Options{
		"tapo": {APIListen: "127.0.0.1:1", RTSPListen: "127.0.0.1:2", SelfBin: "/opt/self", DecoderBin: "/opt/decoder"},
		"v380": {APIListen: "127.0.0.1:3", SelfBin: "/opt/self", DecoderBin: "/opt/decoder", ExecTrace: true},
	}
	snap, err := live.Build(cams, sec, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng := &fakeEngine{}
	engines := map[string]*live.EngineDeps{}
	for t, o := range opts {
		engines[t] = &live.EngineDeps{Opts: o, YAMLPath: filepath.Join(dir, "go2rtc-"+t+".yaml"), Engine: eng}
	}
	lm := live.New(live.Deps{ConfPath: confPath, SecPath: secPath, Engines: engines}, snap, sec)
	ws := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ws-reached") })
	pub := &fakePublicWS{started: make(chan string, 16), gone: make(chan chan struct{})}
	st := site.Open(filepath.Join(dir, "site.json"))
	gs, err := groups.Open(filepath.Join(dir, "layouts.json"))
	if err != nil {
		t.Fatal(err)
	}
	logs := &logLines{}
	deps := Deps{Live: lm, Logf: logs.logf, SettingsFrom: mustPrefixes(t, "192.168.0.0/24"), Auth: a, Hub: h, Reach: rm, WS: ws, Groups: gs, Site: st, PublicWS: pub,
		Static: fstest.MapFS{
			"index.html":           {Data: []byte(indexHTML)},
			"assets/app.js":        {Data: []byte("console.log(1)")},
			"manifest.webmanifest": {Data: []byte(`{"name":"CCTV Viewer","short_name":"CCTV","display":"standalone"}`)},
		}}
	for _, set := range setDeps {
		set(&deps)
	}
	f := &fixture{
		eng: eng, live: lm, auth: a, logs: logs, h: New(deps),
		hub: h, groups: gs, site: st, pub: pub, clock: &clock,
	}
	rec := f.do(t, "POST", "/api/login", `{"password":"test-page-pw"}`, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		f.cookie = c
	}
	if f.cookie == nil {
		t.Fatal("login set no cookie")
	}
	return f
}

func mustPrefixes(t *testing.T, s string) []netip.Prefix {
	t.Helper()
	p, err := ParsePrefixes(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *fixture) do(t *testing.T, method, path, body string, c *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:5555"
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

type camJSON struct {
	ID, Label, Type, Codec, Grid, Full, Reach, State string
	Wait                                             *int
}

func TestCamerasAPI(t *testing.T) {
	f := newFixture(t)

	if rec := f.do(t, "GET", "/api/cameras", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d, want 401", rec.Code)
	}

	f.hub.Block("v380-152", 90*time.Second)
	*f.clock = f.clock.Add(500 * time.Millisecond) // 89.5 s left -> wait 90

	rec := f.do(t, "GET", "/api/cameras", "", f.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("authed: %d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type %q", ct)
	}
	body := rec.Body.String()
	if strings.Contains(body, "rtsp://") {
		t.Errorf("response carries an rtsp URL: %s", body)
	}
	var raw []map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	for _, m := range raw {
		for _, k := range []string{"id", "label", "type", "codec", "grid", "full", "reach", "state", "wait"} {
			if _, ok := m[k]; !ok {
				t.Errorf("camera %v lacks %q", m["id"], k)
			}
		}
		want := 9 // v380 also has lens
		if m["type"] == "v380" {
			want = 10
		}
		if len(m) != want {
			t.Errorf("camera %v has %d fields, want %d: %v", m["id"], len(m), want, m)
		}
	}
	var cams []camJSON
	if err := json.Unmarshal([]byte(body), &cams); err != nil {
		t.Fatal(err)
	}
	if len(cams) != 2 {
		t.Fatalf("got %d cameras: %s", len(cams), body)
	}
	tc, v := cams[0], cams[1]
	if tc.ID != "tc70" || tc.Label != "TC70" || tc.Type != "tapo" || tc.Codec != "h264" ||
		tc.Grid != "tc70" || tc.Full != "tc70" || tc.Reach != "online" || tc.State != "ok" || *tc.Wait != 0 {
		t.Errorf("tc70 = %+v (wait %d)", tc, *tc.Wait)
	}
	if v.ID != "v380-152" || v.Label != "V380 12345678" || v.Type != "v380" || v.Codec != "h265" ||
		v.Grid != "v380-152" || v.Full != "v380-152" || v.Reach != "refused" || v.State != "login_rejected" || *v.Wait != 90 {
		t.Errorf("v380-152 = %+v (wait %d)", v, *v.Wait)
	}
}

func TestCamerasAPIWaitRoundsUp(t *testing.T) {
	f := newFixture(t)
	// Use one of the tc70 grid stream's 6 logins: the next must wait 20 s.
	release, err := f.hub.Acquire("tc70", "tc70", func() {})
	if err != nil {
		t.Fatal(err)
	}
	release(false)
	*f.clock = f.clock.Add(1500 * time.Millisecond) // 18.5 s left -> 19
	var cams []camJSON
	if err := json.Unmarshal(f.do(t, "GET", "/api/cameras", "", f.cookie).Body.Bytes(), &cams); err != nil {
		t.Fatal(err)
	}
	if cams[0].State != "ok" || *cams[0].Wait != 19 {
		t.Errorf("tc70 = %+v (wait %d), want state ok, wait 19", cams[0], *cams[0].Wait)
	}
}

func TestWSRequiresAuth(t *testing.T) {
	f := newFixture(t)
	if rec := f.do(t, "GET", "/api/ws?src=tc70", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated /api/ws: %d, want 401", rec.Code)
	}
	if rec := f.do(t, "GET", "/api/ws?src=tc70", "", f.cookie); rec.Body.String() != "ws-reached" {
		t.Errorf("authed /api/ws did not reach the WS handler: %d %q", rec.Code, rec.Body)
	}
}

func TestLogoutRoute(t *testing.T) {
	f := newFixture(t)
	rec := f.do(t, "POST", "/api/logout", "", f.cookie)
	if rec.Code != http.StatusNoContent {
		t.Errorf("logout: %d", rec.Code)
	}
}

func TestSPAFallback(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/", "/cam/tc70", "/index.html"} {
		rec := f.do(t, "GET", p, "", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != indexHTML {
			t.Errorf("GET %s: %d %q, want 200 index.html", p, rec.Code, rec.Body)
		}
	}
	rec := f.do(t, "GET", "/assets/app.js", "", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "console.log(1)" {
		t.Errorf("GET /assets/app.js: %d %q", rec.Code, rec.Body)
	}
	if rec := f.do(t, "GET", "/api/nope", "", f.cookie); rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/nope: %d, want 404", rec.Code)
	}
}

func TestManifestContentType(t *testing.T) {
	f := newFixture(t)
	for _, m := range []string{"GET", "HEAD"} {
		rec := f.do(t, m, "/manifest.webmanifest", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /manifest.webmanifest: %d", m, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/manifest+json" {
			t.Errorf("%s /manifest.webmanifest: Content-Type %q, want application/manifest+json", m, ct)
		}
	}
	if ct := f.do(t, "GET", "/assets/app.js", "", nil).Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("GET /assets/app.js: Content-Type %q, want text/javascript", ct)
	}
}

func TestAPIRepliesNameThePageBuild(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/api/cameras", "/api/setup", "/api/nope"} {
		if got := f.send(t, opt{}, "GET", p, "").Header().Get("X-Cctv-Build"); got != "index-Test123.js" {
			t.Errorf("%s: X-Cctv-Build = %q", p, got)
		}
	}
	if got := f.send(t, opt{noCookie: true, from: "10.0.32.9:1"}, "GET", "/api/public", "").Header().Get("X-Cctv-Build"); got != "index-Test123.js" {
		t.Errorf("/api/public: X-Cctv-Build = %q", got)
	}
}

func TestPageBuildName(t *testing.T) {
	for in, want := range map[string]string{
		indexHTML: "index-Test123.js",
		`<script type="module" crossorigin src="/assets/index-BMyOieIE.js"></script>
<link rel="stylesheet" crossorigin href="/assets/index-BaAgY2HS.css">
<link rel="icon" href="/icon.svg">`: "index-BMyOieIE.js index-BaAgY2HS.css",
		"<!doctype html><title>x</title>": "",
	} {
		if got := pageBuild(fstest.MapFS{"index.html": {Data: []byte(in)}}); got != want {
			t.Errorf("pageBuild(%q) = %q, want %q", in, got, want)
		}
	}
	if got := pageBuild(fstest.MapFS{}); got != "" {
		t.Errorf("no index.html: %q", got)
	}
}
