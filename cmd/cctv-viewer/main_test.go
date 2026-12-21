package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"cctv-viewer/internal/budget"
	"cctv-viewer/internal/config"
	"cctv-viewer/internal/go2rtcconf"
	"cctv-viewer/internal/guard"
	"cctv-viewer/internal/hub"
	"cctv-viewer/internal/wsproxy"
)

func TestGo2rtcEnvHasOnlyCameraKeys(t *testing.T) {
	cams, err := config.Parse(strings.NewReader("tc70 tapo 192.168.20.189 TC70\nv380-152 v380 192.168.20.152 V380 device=12345678\n"))
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{
		"TC70_USER": "fakeuser", "TC70_PASS": "fakepass", "V380_152_PASS": "fakepass2",
		"PAGE_PASSWORD_HASH": "fakehash", "SESSION_KEY": "fakekey", "OLD_CAM_PASS": "x",
	}
	base := []string{"PATH=/usr/bin", "HOME=/h", "SESSION_KEY=inherited", "PAGE_PASSWORD_HASH=inherited"}
	env := go2rtcEnv(base, secrets, cams)
	want := []string{"PATH=/usr/bin", "HOME=/h", "TC70_PASS=fakepass", "TC70_USER=fakeuser", "V380_152_PASS=fakepass2"}
	if !slices.Equal(env, want) {
		t.Errorf("env = %q\nwant  %q", env, want)
	}
}

// Review fix M7: idle keep-alive connections are closed, but nothing may time
// out a hijacked stream WebSocket.
func TestHTTPServerTimeouts(t *testing.T) {
	srv := httpServer(http.NotFoundHandler(), nil)
	if srv.IdleTimeout != 120*time.Second || srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("IdleTimeout %v, ReadHeaderTimeout %v; want 2m, 10s", srv.IdleTimeout, srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Errorf("ReadTimeout %v, WriteTimeout %v; want none (they would cut live streams)", srv.ReadTimeout, srv.WriteTimeout)
	}
}

func TestReachTargetsUseProbePort(t *testing.T) {
	cams, err := config.Parse(strings.NewReader("tc70 tapo 192.168.20.189 TC70\nv380-152 v380 192.168.20.152 V380 device=12345678\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := reachTargets(cams)
	if got["tc70"] != "192.168.20.189:2020" || got["v380-152"] != "192.168.20.152:8800" || len(got) != 2 {
		t.Errorf("targets = %v", got)
	}
}

func TestRunDirCreatedPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "run")
	if err := prepareRunDir(dir); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Errorf("mode %v, want 0700", st.Mode().Perm())
	}
	if err := prepareRunDir(dir); err != nil { // existing 0700 dir of ours: fine
		t.Errorf("existing 0700 dir refused: %v", err)
	}
}

func TestRunDirExistingWideRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	err := prepareRunDir(dir)
	if err == nil || !strings.Contains(err.Error(), "700") {
		t.Fatalf("err = %v, want a refusal naming mode 700", err)
	}
	st, _ := os.Stat(dir)
	if st.Mode().Perm() != 0o755 {
		t.Errorf("mode changed to %v", st.Mode().Perm())
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := prepareRunDir(link); err == nil {
		t.Error("symlink accepted as run dir")
	}
}

// Ruling R24, wired as in serve: a go2rtc producer-failure line for one
// stream ends that stream's proxied WebSockets, a lingering upstream
// included, and leaves the others alone.
func TestProducerFailureLineDropsOnlyThatStream(t *testing.T) {
	cams, err := config.Parse(strings.NewReader("tc70 tapo 192.168.20.189 TC70\nv380-152 v380 192.168.20.152 V380 device=12345678\n"))
	if err != nil {
		t.Fatal(err)
	}
	// fake go2rtc: every WebSocket echoes; upEnded gets the stream of each
	// upstream connection that ends
	upEnded := make(chan string, 8)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { upEnded <- r.URL.Query().Get("src") }()
		defer c.CloseNow()
		for {
			typ, msg, err := c.Read(r.Context())
			if err != nil || c.Write(r.Context(), typ, msg) != nil {
				return
			}
		}
	}))
	defer up.Close()

	holds := make(chan string, 8)
	h := hub.New(budget.New(20*time.Second, 10*time.Minute, 6, time.Now), func(ctx context.Context, s string) error {
		holds <- s
		<-ctx.Done()
		return nil
	}, time.Minute, time.Now)
	streamCamera := map[string]string{"tc70": "tc70", "v380-152": "v380-152"}
	px := wsproxy.New(wsproxy.Fixed(strings.TrimPrefix(up.URL, "http://")), h, guard.New(h, nil), hub.LookupMap(streamCamera)).(*wsproxy.Proxy)
	px.Linger = 5 * time.Second
	gw := httptest.NewServer(px)
	defer gw.Close()

	srcs, err := go2rtcconf.Sources(cams, go2rtcconf.Options{SelfBin: "/x/cctv-viewer", DecoderBin: "/x/V380Decoder"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var logs []string
	onLine := producerWatch(srcs, h, px, func(f string, a ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(f, a...))
		mu.Unlock()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	open := func(src string) *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(gw.URL, "http")+"/api/ws?src="+src, nil)
		if err != nil {
			t.Fatalf("dial %s: %v", src, err)
		}
		t.Cleanup(func() { c.CloseNow() })
		if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"mse"}`)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.Read(ctx); err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		return c
	}
	// A viewer that left normally: its upstream lingers (R14) and the hub
	// starts its holder.
	gone := open("tc70")
	if err := gone.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-holds:
	case <-time.After(2 * time.Second):
		t.Fatal("no holder after a healthy release")
	}
	tc70a, tc70b, v380 := open("tc70"), open("tc70"), open("v380-152")

	start := time.Now()
	onLine(`15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="read tcp 192.168.0.10:58069->192.168.20.189:554: i/o timeout" url=rtsp://***@192.168.20.189:554/stream2`)

	for _, c := range []*websocket.Conn{tc70a, tc70b} {
		if _, _, err := c.Read(ctx); err == nil {
			t.Fatal("tc70 session still open after its producer failed")
		}
	}
	for range 3 { // the lingering upstream and both live ones, long before the 5 s linger
		select {
		case src := <-upEnded:
			if src != "tc70" {
				t.Fatalf("upstream of %s ended", src)
			}
		case <-time.After(time.Second):
			t.Fatal("a tc70 upstream is still open after the drop")
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("tc70 upstreams closed after %v", d)
	}
	still := `{"type":"mse","value":"still here"}` // the proxy forwards only mse requests
	if err := v380.Write(ctx, websocket.MessageText, []byte(still)); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := v380.Read(ctx); err != nil || string(msg) != still {
		t.Fatalf("v380 session hurt: %q %v", msg, err)
	}
	if h.State("tc70", nil).Rejected {
		t.Fatal("camera blocked by a producer failure")
	}
	select {
	case s := <-holds:
		t.Fatalf("holder started for %s", s)
	case <-time.After(100 * time.Millisecond):
	}
	mu.Lock()
	defer mu.Unlock()
	want := "stream tc70: camera stream failed, viewers dropped so reconnects go through the login budget"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("logs = %q", logs)
	}
}

func TestMigrateConfigCopiesOnce(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "cameras.conf")
	def := filepath.Join(dir, "cfg", "cameras.conf")
	content := "cam1 tapo 192.168.20.5 \"Cam 1\"\n"
	if err := os.WriteFile(legacy, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	if err := migrateConfig(def, legacy, true, false, logf); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(def)
	if err != nil || string(got) != content {
		t.Fatalf("copied = %q, %v", got, err)
	}
	if st, _ := os.Stat(def); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
	if len(logs) != 1 || logs[0] != "moved camera list to "+def {
		t.Errorf("logs = %q", logs)
	}
	// second start: the default exists, so a changed legacy file is not copied again
	if err := os.WriteFile(legacy, []byte("other tapo 192.168.20.6 \"X\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := migrateConfig(def, legacy, true, false, logf); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(def)
	if string(got) != content || len(logs) != 1 {
		t.Errorf("second run changed the file or logged: %q %q", got, logs)
	}
}

func TestMigrateConfigNotWithExplicitPath(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "cameras.conf")
	if err := os.WriteFile(legacy, []byte("cam1 tapo 192.168.20.5 \"Cam 1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mine", "cameras.conf")
	if err := migrateConfig(path, legacy, false, false, t.Logf); err != nil {
		t.Fatal(err)
	}
	cams, err := config.Load(path)
	if err != nil || len(cams) != 0 {
		t.Fatalf("explicit path got the legacy list: %v %v", cams, err)
	}
}

// An install that already has a page password lost its camera list only through
// a mistyped -config: refuse to start rather than come up with no cameras.
func TestMigrateConfigRefusesMissingExplicitPathOnceSetUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "camera.conf") // typo for cameras.conf
	err := migrateConfig(path, filepath.Join(dir, "none.conf"), false, true, t.Logf)
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "-config") {
		t.Fatalf("err = %v, want a refusal naming %s and -config", err, path)
	}
	if _, err := os.Stat(path); !errors.Is(err, iofs.ErrNotExist) {
		t.Errorf("an empty list was created anyway: %v", err)
	}
}

// The default path can't be mistyped: a set-up install with no list there gets an empty one.
func TestMigrateConfigDefaultPathStillCreatedOnceSetUp(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "cfg", "cameras.conf")
	if err := migrateConfig(def, filepath.Join(dir, "none.conf"), true, true, t.Logf); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(def); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateCreatesEmptyList(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "cfg", "cameras.conf")
	if err := migrateConfig(def, filepath.Join(dir, "none.conf"), true, false, t.Logf); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(def)
	if err != nil || string(b) != string(config.Format(nil)) {
		t.Fatalf("file = %q, %v", b, err)
	}
	if st, _ := os.Stat(def); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
}

func TestResetPasswordClearsHash(t *testing.T) {
	sec := filepath.Join(t.TempDir(), "secrets.env")
	if err := os.WriteFile(sec, []byte("# keep\nPAGE_PASSWORD_HASH=fakehash\nKEEP_ME=1\nOTHER=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs []string
	if err := resetPassword(sec, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(sec)
	if string(b) != "# keep\nKEEP_ME=1\nOTHER=2\n" {
		t.Errorf("file = %q", b)
	}
	if len(logs) != 1 || logs[0] != "page password cleared; open the page to set a new one" {
		t.Errorf("logs = %q", logs)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// A start with nothing on disk: the gateway creates its directory, secrets
// file and camera list, and offers first-run setup.
func TestServeStartsWithNoSecrets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()
	t.Chdir(work) // no legacy ./cameras.conf here
	fake := filepath.Join(work, "go2rtc")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	listen := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-go2rtc", fake, "-listen", listen, "-run-dir", filepath.Join(work, "run"),
			"-go2rtc-api", freeAddr(t), "-go2rtc-rtsp", freeAddr(t)})
	}()
	var body string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + listen + "/api/setup")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			body = string(b)
			break
		}
		select {
		case err := <-done:
			t.Fatalf("serve ended early: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !strings.Contains(body, `"needed":true`) {
		t.Fatalf("/api/setup = %q", body)
	}
	dir := filepath.Join(home, ".config", "cctv-viewer")
	for p, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "secrets.env"): 0o600, filepath.Join(dir, "cameras.conf"): 0o600} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s mode %v, want %v", filepath.Base(p), st.Mode().Perm(), want)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

// startServe runs the gateway with a fake go2rtc until the page answers.
// It returns a stop function, or the error if run ended early.
func startServe(t *testing.T, work string, args ...string) (stop func(), early error) {
	t.Helper()
	fake := filepath.Join(work, "go2rtc")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	listen := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, append([]string{"-go2rtc", fake, "-listen", listen, "-run-dir", filepath.Join(work, "run"),
			"-go2rtc-api", freeAddr(t), "-go2rtc-rtsp", freeAddr(t)}, args...))
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get("http://" + listen + "/api/setup"); err == nil {
			resp.Body.Close()
			return func() {
				cancel()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("serve did not stop")
				}
			}, nil
		}
		select {
		case err := <-done:
			cancel()
			return nil, err
		case <-time.After(50 * time.Millisecond):
		}
	}
	cancel()
	t.Fatal("serve did not answer")
	return nil, nil
}

// -secrets defaults to the camera list's folder, like -layouts and -site: a
// -config elsewhere must never read or create ~/.config/cctv-viewer/secrets.env.
func TestServeSecretsDefaultNextToConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()
	t.Chdir(work)
	conf := filepath.Join(work, "settings", "cameras.conf")
	stop, early := startServe(t, work, "-config", conf)
	if early != nil {
		t.Fatalf("serve ended early: %v", early)
	}
	stop()
	st, err := os.Stat(filepath.Join(work, "settings", "secrets.env"))
	if err != nil {
		t.Fatalf("no secrets.env next to the camera list: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("secrets.env mode %v, want 0600", st.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "cctv-viewer", "secrets.env")); !errors.Is(err, iofs.ErrNotExist) {
		t.Errorf("~/.config/cctv-viewer/secrets.env was touched: %v", err)
	}
}

// An install from before this fix (-config elsewhere, its secrets still in
// ~/.config/cctv-viewer) must not start with a new, empty secrets file: that
// would offer first-run setup, letting anyone on -settings-from choose the
// page password. It is refused with how to move the file.
func TestServeRefusesSecretsLeftAtOldDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()
	t.Chdir(work)
	conf := filepath.Join(work, "settings", "cameras.conf")
	legacy := filepath.Join(home, ".config", "cctv-viewer", "secrets.env")
	for _, f := range []string{conf, legacy} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stop, early := startServe(t, work, "-config", conf)
	if stop != nil {
		stop()
		t.Fatal("serve started; want a refusal")
	}
	want := filepath.Join(work, "settings", "secrets.env")
	if early == nil || !strings.Contains(early.Error(), legacy) || !strings.Contains(early.Error(), want) || !strings.Contains(early.Error(), "-secrets") {
		t.Fatalf("err = %v, want a refusal naming %s, %s and -secrets", early, legacy, want)
	}
	if _, err := os.Stat(want); !errors.Is(err, iofs.ErrNotExist) {
		t.Errorf("a new secrets.env was created anyway: %v", err)
	}
}

func TestCheckSecretsMoved(t *testing.T) {
	dir := t.TempDir()
	touch := func(p string) string {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	conf, sec, legacy := filepath.Join(dir, "cameras.conf"), filepath.Join(dir, "secrets.env"), filepath.Join(dir, "old.env")
	none := filepath.Join(dir, "missing")
	if err := checkSecretsMoved(sec, conf, legacy); err != nil {
		t.Errorf("fresh folder, nothing anywhere: %v", err)
	}
	touch(legacy)
	if err := checkSecretsMoved(sec, conf, legacy); err != nil {
		t.Errorf("fresh folder (no camera list yet): %v", err)
	}
	touch(conf)
	if err := checkSecretsMoved(sec, conf, none); err != nil {
		t.Errorf("no old secrets file: %v", err)
	}
	if err := checkSecretsMoved(legacy, conf, legacy); err != nil {
		t.Errorf("the default folder itself: %v", err)
	}
	if err := checkSecretsMoved(sec, conf, legacy); err == nil {
		t.Error("camera list here, secrets only at the old default: want a refusal")
	}
	touch(sec)
	if err := checkSecretsMoved(sec, conf, legacy); err != nil {
		t.Errorf("secrets next to the camera list: %v", err)
	}
}
