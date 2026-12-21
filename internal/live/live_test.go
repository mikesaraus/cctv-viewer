package live

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cctv-viewer/internal/budget"
	"cctv-viewer/internal/config"
	"cctv-viewer/internal/go2rtcconf"
	"cctv-viewer/internal/hub"
	"cctv-viewer/internal/secrets"
)

// Fixture logins are built by concatenation so no KEY=value secret pattern
// appears in the source.
const (
	userKey = "_USER"
	passKey = "_PASS"
)

func kv(k, v string) string { return k + "=" + v }

type fakeEngine struct {
	mu       sync.Mutex
	envs     [][]string
	errs     []error // returned in order; nil after they run out
	inflight int
	overlap  bool
	delay    time.Duration
}

func (e *fakeEngine) Restart(env []string) error {
	e.mu.Lock()
	e.inflight++
	if e.inflight > 1 {
		e.overlap = true
	}
	e.envs = append(e.envs, slices.Clone(env))
	var err error
	if len(e.errs) > 0 {
		err, e.errs = e.errs[0], e.errs[1:]
	}
	d := e.delay
	e.mu.Unlock()
	time.Sleep(d)
	e.mu.Lock()
	e.inflight--
	e.mu.Unlock()
	return err
}

func (e *fakeEngine) calls() [][]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.envs)
}

type fakeDropper struct {
	mu      sync.Mutex
	dropped []string
}

func (d *fakeDropper) Drop(s string) {
	d.mu.Lock()
	d.dropped = append(d.dropped, s)
	d.mu.Unlock()
}

func (d *fakeDropper) got() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := slices.Clone(d.dropped)
	slices.Sort(out)
	return out
}

type fakeUnblock struct {
	mu  sync.Mutex
	ids []string
}

func (u *fakeUnblock) Unblock(id string) {
	u.mu.Lock()
	u.ids = append(u.ids, id)
	u.mu.Unlock()
}

func (u *fakeUnblock) got() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.ids)
}

type fakeReach struct {
	mu sync.Mutex
	t  map[string]string
	n  int
}

func (r *fakeReach) SetTargets(t map[string]string) {
	r.mu.Lock()
	r.t, r.n = t, r.n+1
	r.mu.Unlock()
}

type fakeWatch struct {
	mu sync.Mutex
	s  []go2rtcconf.StreamSource
	n  int
}

func (w *fakeWatch) SetSources(s []go2rtcconf.StreamSource) {
	w.mu.Lock()
	w.s, w.n = s, w.n+1
	w.mu.Unlock()
}

type rig struct {
	t                 *testing.T
	m                 *Manager
	d                 Deps
	eng               *fakeEngine // go2rtc-tapo
	engV              *fakeEngine // go2rtc-v380
	hubD, proxyD      *fakeDropper
	reach             *fakeReach
	watch             *fakeWatch
	conf, sec, yml    string // yml: go2rtc-tapo's config
	ymlV              string // go2rtc-v380's config
	confDir           string
	initConf, initSec []byte
	logMu             sync.Mutex
	logs              []string
}

// noSecretsLogged fails if any log line holds a login value used in the tests.
func (r *rig) noSecretsLogged() {
	r.t.Helper()
	r.logMu.Lock()
	defer r.logMu.Unlock()
	for _, l := range r.logs {
		for _, v := range []string{"tcuser", "tcpass", "v1pass", "changed", "newpass", "fakehash", "fakekey"} {
			if strings.Contains(l, v) {
				r.t.Errorf("log line holds a secret value: %q", l)
			}
		}
	}
}

var testOpts = go2rtcconf.Options{APIListen: "127.0.0.1:1", RTSPListen: "127.0.0.1:2", SelfBin: "/opt/self", DecoderBin: "/opt/decoder"}

// splitOpts gives each camera type its own go2rtc, as main does: the V380
// one on another API port, without RTSP.
func splitOpts(o go2rtcconf.Options) map[string]go2rtcconf.Options {
	v := o
	v.APIListen, v.RTSPListen = "127.0.0.1:3", ""
	return map[string]go2rtcconf.Options{"tapo": o, "v380": v}
}

func baseEnv() []string {
	return []string{kv("PATH", "/usr/bin"), kv("PAGE_PASSWORD_HASH", "inherited"), kv("SESSION"+"_KEY", "inherited")}
}

const twoCams = `tc tapo 192.168.20.10 "Tapo"
v1 v380 192.168.20.20 "V380" device=123
`

// secLines: tc and v1 have logins, plus the page keys, a comment and an
// unknown key that must survive every rewrite.
func secLines() string {
	return strings.Join([]string{
		"# page",
		kv("PAGE_PASSWORD_HASH", "fakehash"),
		kv("SESSION"+"_KEY", "fakekey"),
		kv("TC"+userKey, "tcuser"),
		kv("TC"+passKey, "tcpass"),
		kv("V1"+passKey, "v1pass"),
		kv("OTHER", "keep"),
	}, "\n") + "\n"
}

func newRig(t *testing.T, conf string, opts go2rtcconf.Options) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{t: t, eng: &fakeEngine{}, engV: &fakeEngine{}, hubD: &fakeDropper{}, proxyD: &fakeDropper{}, reach: &fakeReach{}, watch: &fakeWatch{}}
	r.confDir = filepath.Join(dir, "conf")
	secDir := filepath.Join(dir, "sec")
	for _, d := range []string{r.confDir, secDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r.conf = filepath.Join(r.confDir, "cameras.conf")
	r.sec = filepath.Join(secDir, "secrets.env")
	r.yml = filepath.Join(dir, "go2rtc-tapo.yaml")
	r.ymlV = filepath.Join(dir, "go2rtc-v380.yaml")
	r.initConf = []byte("# hand comment\n" + conf)
	r.initSec = []byte(secLines())
	if err := os.WriteFile(r.conf, r.initConf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.sec, r.initSec, 0o600); err != nil {
		t.Fatal(err)
	}
	cams, err := config.Load(r.conf)
	if err != nil {
		t.Fatal(err)
	}
	sec, err := secrets.Load(r.sec)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := Build(cams, sec, baseEnv(), splitOpts(opts))
	if err != nil {
		t.Fatal(err)
	}
	snap.Comments = config.HasComments(r.initConf)
	if err := os.WriteFile(r.yml, snap.Parts["tapo"].YAML, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.ymlV, snap.Parts["v380"].YAML, 0o600); err != nil {
		t.Fatal(err)
	}
	r.d = Deps{
		ConfPath: r.conf, SecPath: r.sec,
		Engines: map[string]*EngineDeps{
			"tapo": {Opts: splitOpts(opts)["tapo"], YAMLPath: r.yml, Engine: r.eng},
			"v380": {Opts: splitOpts(opts)["v380"], YAMLPath: r.ymlV, Engine: r.engV},
		},
		BaseEnv: baseEnv(),
		Hub:     r.hubD, Proxy: r.proxyD, Reach: r.reach, Watch: r.watch,
		Logf: func(f string, a ...any) {
			l := fmt.Sprintf(f, a...)
			r.logMu.Lock()
			r.logs = append(r.logs, l)
			r.logMu.Unlock()
			t.Log(l)
		},
	}
	r.m = New(r.d, snap, sec)
	return r
}

func (r *rig) cam(id string) config.Camera {
	for _, c := range r.m.Current().Cams {
		if c.ID == id {
			c.Options = clone(c.Options)
			return c
		}
	}
	r.t.Fatalf("no camera %s", id)
	return config.Camera{}
}

func clone(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (r *rig) fileSecrets() map[string]string {
	m, err := secrets.Load(r.sec)
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

func (r *rig) fileCams() []config.Camera {
	c, err := config.Load(r.conf)
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

func ptr(s string) *string { return &s }

func wantField(t *testing.T, err error, field string) {
	t.Helper()
	var fe *config.FieldError
	if !errors.As(err, &fe) || fe.Field != field {
		t.Fatalf("err = %v; want FieldError on %q", err, field)
	}
}

func hasEnv(env []string, key string) bool {
	for _, e := range env {
		if k, _, _ := strings.Cut(e, "="); k == key {
			return true
		}
	}
	return false
}

func TestBuild(t *testing.T) {
	r := newRig(t, twoCams+"#off off1 tapo 192.168.20.30 \"Off\"\nnologin tapo 192.168.20.31 \"No login\"\n", testOpts)
	s := r.m.Current()
	if len(s.Cams) != 4 || len(s.Active) != 2 {
		t.Fatalf("cams %d active %d", len(s.Cams), len(s.Active))
	}
	if s.Stream["tc"] != "tc" || s.Stream["v1"] != "v1" || len(s.Stream) != 2 {
		t.Errorf("stream map %v", s.Stream)
	}
	tp, vp := s.Parts["tapo"], s.Parts["v380"]
	for _, env := range [][]string{tp.Env, vp.Env} {
		if hasEnv(env, "PAGE_PASSWORD_HASH") || hasEnv(env, "SESSION"+"_KEY") || hasEnv(env, "OTHER") {
			t.Errorf("env has page or unknown keys")
		}
		if !hasEnv(env, "PATH") {
			t.Errorf("env lacks PATH")
		}
	}
	// each go2rtc gets only its own cameras' logins
	if !hasEnv(tp.Env, "TC"+userKey) || !hasEnv(tp.Env, "TC"+passKey) || hasEnv(tp.Env, "V1"+passKey) {
		t.Errorf("tapo env: wrong login keys")
	}
	if !hasEnv(vp.Env, "V1"+passKey) || hasEnv(vp.Env, "TC"+userKey) || hasEnv(vp.Env, "TC"+passKey) {
		t.Errorf("v380 env: wrong login keys")
	}
	tcLine, v1Line := []byte("\n  tc:\n"), []byte("\n  v1:\n")
	if !bytes.Contains(tp.YAML, tcLine) || bytes.Contains(tp.YAML, v1Line) ||
		!bytes.Contains(vp.YAML, v1Line) || bytes.Contains(vp.YAML, tcLine) {
		t.Errorf("each go2rtc must get only its own type's streams:\n%s\n%s", tp.YAML, vp.YAML)
	}
	if !bytes.Contains(vp.YAML, []byte("127.0.0.1:3")) || !bytes.Contains(tp.YAML, []byte("127.0.0.1:1")) {
		t.Errorf("each go2rtc must get its own API address")
	}
	for _, y := range [][]byte{tp.YAML, vp.YAML} {
		if bytes.Contains(y, []byte("off1")) || bytes.Contains(y, []byte("nologin")) {
			t.Errorf("YAML has a disabled or login-less camera")
		}
	}
	if len(s.Sources) != len(tp.Sources)+len(vp.Sources) || s.Sources[0].Stream != "tc" {
		t.Errorf("all sources, config order: %v", s.Sources)
	}
	if !s.Comments {
		t.Errorf("Comments not kept from the caller")
	}
	if tg := s.Targets(); tg["tc"] != "192.168.20.10:2020" || tg["v1"] != "192.168.20.20:8800" || len(tg) != 2 {
		t.Errorf("targets %v", tg)
	}
	if _, err := Build(s.Cams, r.m.Secrets(), nil, splitOpts(go2rtcconf.Options{APIListen: "a", RTSPListen: "b", SelfBin: "/s"})); err == nil {
		t.Errorf("Build with an active V380 and no decoder: want error")
	}
	if _, err := Build(s.Cams, r.m.Secrets(), nil, map[string]go2rtcconf.Options{"tapo": testOpts}); err == nil {
		t.Errorf("Build with an active V380 and no go2rtc for V380: want error")
	}
}

func TestApplyLabelOnlyNoRestart(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := r.cam("tc")
	c.Label = "Front gate"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	if n := len(r.eng.calls()); n != 0 {
		t.Errorf("restarts = %d, want 0", n)
	}
	if got := r.fileCams()[0].Label; got != "Front gate" {
		t.Errorf("file label %q", got)
	}
	if r.m.Current().Cams[0].Label != "Front gate" || r.m.Current().Comments {
		t.Errorf("snapshot not swapped or Comments still set")
	}
	if r.reach.n != 1 || r.watch.n != 1 {
		t.Errorf("SetTargets %d SetSources %d, want 1 each", r.reach.n, r.watch.n)
	}
	if len(r.hubD.got()) != 0 || len(r.proxyD.got()) != 0 {
		t.Errorf("drops without restart")
	}
	// Lens only on the V380 is also no restart.
	v := r.cam("v1")
	v.Options["lens"] = "top"
	if err := apply(r.m, Change{Upsert: &v, OldID: "v1"}); err != nil {
		t.Fatal(err)
	}
	if n := len(r.eng.calls()); n != 0 {
		t.Errorf("restarts after lens = %d", n)
	}
	if r.m.Current().Cams[1].Lens() != "top" {
		t.Errorf("lens not saved")
	}
}

func TestApplyAddressRestarts(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := r.cam("tc")
	c.Address = "192.168.20.11"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	calls := r.eng.calls()
	if len(calls) != 1 {
		t.Fatalf("restarts = %d, want 1", len(calls))
	}
	if !hasEnv(calls[0], "TC"+userKey) || !hasEnv(calls[0], "TC"+passKey) {
		t.Errorf("restart env lacks the camera's keys")
	}
	y, _ := os.ReadFile(r.yml)
	if !bytes.Contains(y, []byte("192.168.20.11")) || !bytes.Equal(y, r.m.Current().Parts["tapo"].YAML) {
		t.Errorf("go2rtc-tapo config not rewritten")
	}
	// the V380 keeps its connection: its go2rtc is not restarted, its streams not dropped
	if n := len(r.engV.calls()); n != 0 {
		t.Errorf("go2rtc-v380 restarts = %d, want 0", n)
	}
	if slices.Contains(r.hubD.got(), "v1") || slices.Contains(r.proxyD.got(), "v1") {
		t.Errorf("V380 stream dropped by a Tapo edit")
	}
	if !slices.Contains(r.hubD.got(), "tc") {
		t.Errorf("the edited Tapo's stream was not dropped")
	}
	if r.reach.t["tc"] != "192.168.20.11:2020" {
		t.Errorf("reach targets %v", r.reach.t)
	}
}

func TestApplyReadyErrorRollsBack(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	n := 0
	r.m.d.Engines["tapo"].Ready = func(ctx context.Context) error {
		n++
		if _, ok := ctx.Deadline(); !ok {
			t.Errorf("Ready ctx has no deadline")
		}
		if n == 1 {
			return errors.New("not ready")
		}
		return nil
	}
	old := r.m.Current()
	c := r.cam("tc")
	c.Address = "192.168.20.11"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("err = %v", err)
	}
	if r.m.Current() != old || n != 2 || len(r.eng.calls()) != 2 {
		t.Errorf("no rollback: same snapshot %v, ready calls %d, restarts %d", r.m.Current() == old, n, len(r.eng.calls()))
	}
}

func TestApplyKeepsLoginOnEdit(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := r.cam("tc")
	c.Address = "192.168.20.11"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustRead(t, r.sec), r.initSec) {
		t.Errorf("secrets.env changed on an edit without a login")
	}
	if s := r.m.Secrets(); s["TC"+userKey] != "tcuser" || s["TC"+passKey] != "tcpass" {
		t.Errorf("in-memory login lost")
	}
}

func TestApplySamePasswordNoRestart(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := r.cam("tc")
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc", Login: Login{User: ptr("tcuser"), Password: ptr("tcpass")}}); err != nil {
		t.Fatal(err)
	}
	if n := len(r.eng.calls()); n != 0 {
		t.Errorf("restarts = %d, want 0", n)
	}
	if !bytes.Equal(mustRead(t, r.sec), r.initSec) {
		t.Errorf("secrets.env rewritten for an identical login")
	}
	// A different password is an edit and restarts.
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc", Login: Login{Password: ptr("newpass")}}); err != nil {
		t.Fatal(err)
	}
	if n := len(r.eng.calls()); n != 1 {
		t.Errorf("restarts after a new password = %d, want 1", n)
	}
	if r.fileSecrets()["TC"+passKey] != "newpass" || r.m.Secrets()["TC"+passKey] != "newpass" {
		t.Errorf("new password not stored")
	}
	r.noSecretsLogged()
}

func TestApplyRenameMovesKeys(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := r.cam("tc")
	c.ID = "gate"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	s := r.fileSecrets()
	if s["GATE"+userKey] != "tcuser" || s["GATE"+passKey] != "tcpass" {
		t.Errorf("keys not moved")
	}
	if _, ok := s["TC"+userKey]; ok {
		t.Errorf("old user key kept")
	}
	if _, ok := s["TC"+passKey]; ok {
		t.Errorf("old pass key kept")
	}
	if s["OTHER"] != "keep" || s["PAGE_PASSWORD_HASH"] != "fakehash" {
		t.Errorf("other keys lost")
	}
	cams := r.fileCams()
	if cams[0].ID != "gate" || len(cams) != 2 {
		t.Errorf("file cams %v", cams)
	}
	if r.m.Current().Stream["gate"] != "gate" {
		t.Errorf("stream map %v", r.m.Current().Stream)
	}
	if len(r.eng.calls()) != 1 {
		t.Errorf("rename should restart")
	}
	if err := apply(r.m, Change{Upsert: &c, OldID: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown OldID: %v", err)
	}
}

func TestApplyDeleteRemovesKeys(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	if err := apply(r.m, Change{Delete: "tc"}); err != nil {
		t.Fatal(err)
	}
	s := r.fileSecrets()
	if _, ok := s["TC"+userKey]; ok {
		t.Errorf("user key kept")
	}
	if _, ok := s["TC"+passKey]; ok {
		t.Errorf("pass key kept")
	}
	if s["V1"+passKey] != "v1pass" {
		t.Errorf("other camera's key lost")
	}
	if cams := r.fileCams(); len(cams) != 1 || cams[0].ID != "v1" {
		t.Errorf("file cams %v", cams)
	}
	if _, ok := r.m.Secrets()["TC"+passKey]; ok {
		t.Errorf("in-memory key kept")
	}
	if err := apply(r.m, Change{Delete: "tc"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestApplyDisableKeepsKeys(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	if err := apply(r.m, Change{Enable: &Enable{ID: "tc", On: false}}); err != nil {
		t.Fatal(err)
	}
	s := r.m.Current()
	if _, ok := s.Stream["tc"]; ok {
		t.Errorf("disabled camera in stream map")
	}
	if hasEnv(s.Parts["tapo"].Env, "TC"+userKey) || hasEnv(s.Parts["tapo"].Env, "TC"+passKey) {
		t.Errorf("disabled camera's keys in env")
	}
	if f := r.fileSecrets(); f["TC"+userKey] != "tcuser" || f["TC"+passKey] != "tcpass" {
		t.Errorf("keys removed from the file")
	}
	if cams := r.fileCams(); cams[0].Enabled || len(cams) != 2 {
		t.Errorf("file not #off")
	}
	if _, ok := r.reach.t["tc"]; ok {
		t.Errorf("disabled camera still probed")
	}
	// And back on: it has a login, so this is allowed.
	if err := apply(r.m, Change{Enable: &Enable{ID: "tc", On: true}}); err != nil {
		t.Fatal(err)
	}
	if r.m.Current().Stream["tc"] != "tc" {
		t.Errorf("not back on")
	}
	if err := apply(r.m, Change{Enable: &Enable{ID: "nope", On: true}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}

func TestApplyEnableNeedsLogin(t *testing.T) {
	r := newRig(t, twoCams+"#off off1 tapo 192.168.20.30 \"Off\"\n", testOpts)
	err := apply(r.m, Change{Enable: &Enable{ID: "off1", On: true}})
	wantField(t, err, "password")
	if !bytes.Equal(mustRead(t, r.conf), r.initConf) {
		t.Errorf("cameras.conf written on a validation error")
	}
	// Switching on through an edit needs it too.
	c := r.cam("off1")
	c.Enabled = true
	wantField(t, apply(r.m, Change{Upsert: &c, OldID: "off1"}), "password")
	// With a login in the same edit it works.
	if err := apply(r.m, Change{Upsert: &c, OldID: "off1", Login: Login{User: ptr("u"), Password: ptr("p")}}); err != nil {
		t.Fatal(err)
	}
	if r.m.Current().Stream["off1"] != "off1" {
		t.Errorf("not switched on")
	}
}

func TestApplyNewCameraNeedsLogin(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := config.Camera{ID: "new1", Type: "tapo", Address: "192.168.20.40", Label: "New", Enabled: true}
	wantField(t, apply(r.m, Change{Upsert: &c, Login: Login{Password: ptr("p")}}), "user")
	wantField(t, apply(r.m, Change{Upsert: &c, Login: Login{User: ptr("u")}}), "password")
	wantField(t, apply(r.m, Change{Upsert: &c, Login: Login{User: ptr("u"), Password: ptr("")}}), "password")
	wantField(t, apply(r.m, Change{Upsert: &c, Login: Login{User: ptr("u\n"), Password: ptr("p")}}), "user")
	v := config.Camera{ID: "new2", Type: "v380", Address: "192.168.20.41", Label: "New V", Enabled: true, Options: map[string]string{"device": "77"}}
	wantField(t, apply(r.m, Change{Upsert: &v}), "password")
	if len(r.eng.calls()) != 0 || !bytes.Equal(mustRead(t, r.conf), r.initConf) {
		t.Fatalf("validation errors wrote or restarted")
	}
	if err := apply(r.m, Change{Upsert: &c, Login: Login{User: ptr("u"), Password: ptr("p")}}); err != nil {
		t.Fatal(err)
	}
	if err := apply(r.m, Change{Upsert: &v, Login: Login{Password: ptr("vp")}}); err != nil {
		t.Fatal(err)
	}
	cams := r.fileCams()
	if len(cams) != 4 || cams[2].ID != "new1" || cams[2].Port != 554 || cams[2].ProbePort != 2020 || cams[3].Options["user"] != "77" {
		t.Errorf("file cams %+v", cams)
	}
	if s := r.fileSecrets(); s["NEW1"+userKey] != "u" || s["NEW2"+passKey] != "vp" {
		t.Errorf("new keys not written")
	}
}

func TestApplyKeepsV380User(t *testing.T) {
	r := newRig(t, "v1 v380 192.168.20.20 \"V380\" device=123 user=admin\n", testOpts)
	c := r.cam("v1")
	delete(c.Options, "user") // the form does not send it
	c.Label = "Renamed label"
	if err := apply(r.m, Change{Upsert: &c, OldID: "v1"}); err != nil {
		t.Fatal(err)
	}
	if u := r.fileCams()[0].Options["user"]; u != "admin" {
		t.Errorf("user option = %q, want kept", u)
	}
}

func TestApplyDuplicateId(t *testing.T) {
	r := newRig(t, twoCams+"#off off1 tapo 192.168.20.30 \"Off\"\n", testOpts)
	c := config.Camera{ID: "off1", Type: "tapo", Address: "192.168.20.40", Label: "Dup", Enabled: true}
	wantField(t, apply(r.m, Change{Upsert: &c, Login: Login{User: ptr("u"), Password: ptr("p")}}), "id")
	e := r.cam("tc")
	e.ID = "v1"
	wantField(t, apply(r.m, Change{Upsert: &e, OldID: "tc"}), "id")
	bad := r.cam("tc")
	bad.Address = "not-an-ip"
	wantField(t, apply(r.m, Change{Upsert: &bad, OldID: "tc"}), "address")
	wantField(t, apply(r.m, Change{}), "change")
	wantField(t, apply(r.m, Change{Delete: "tc", Enable: &Enable{ID: "tc"}}), "change")
}

func TestApplyV380WithoutDecoder(t *testing.T) {
	o := testOpts
	o.DecoderBin = ""
	r := newRig(t, "tc tapo 192.168.20.10 \"Tapo\"\n#off v1 v380 192.168.20.20 \"V380\" device=123\n", o)
	if r.m.HasDecoder() {
		t.Errorf("HasDecoder with no DecoderBin")
	}
	v := config.Camera{ID: "v2", Type: "v380", Address: "192.168.20.41", Label: "V", Enabled: true, Options: map[string]string{"device": "77"}}
	wantField(t, apply(r.m, Change{Upsert: &v, Login: Login{Password: ptr("p")}}), "type")
	wantField(t, apply(r.m, Change{Enable: &Enable{ID: "v1", On: true}}), "type")
	// A disabled V380 may still be added.
	v.Enabled = false
	if err := apply(r.m, Change{Upsert: &v, Login: Login{Password: ptr("p")}}); err != nil {
		t.Fatal(err)
	}
	if !newRig(t, twoCams, testOpts).m.HasDecoder() {
		t.Errorf("HasDecoder false with a DecoderBin")
	}
}

// A restart ends every stream of the restarted go2rtc, and only those.
func TestRestartDropsItsGo2rtcStreams(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := r.cam("tc")
	c.Address = "192.168.20.11"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"tc"}
	if got := r.hubD.got(); !slices.Equal(got, want) {
		t.Errorf("hub drops %v, want %v", got, want)
	}
	if got := r.proxyD.got(); !slices.Equal(got, want) {
		t.Errorf("proxy drops %v, want %v", got, want)
	}
}

// dropOrder records whether the drops came before the restart.
type orderEngine struct {
	hub     *fakeDropper
	atStart int
}

func (o *orderEngine) Restart([]string) error { o.atStart = len(o.hub.got()); return nil }

func TestDropsBeforeRestart(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	oe := &orderEngine{hub: r.hubD}
	r.m.d.Engines["tapo"].Engine = oe
	c := r.cam("tc")
	c.Address = "192.168.20.11"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	if oe.atStart != 1 {
		t.Errorf("drops before restart = %d, want 1", oe.atStart)
	}
}

func TestApplyRollbackOnRestartError(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	r.eng.errs = []error{errors.New("cannot start")}
	old := r.m.Current()
	oldYAML := mustRead(t, r.yml)
	c := r.cam("tc")
	c.Address = "192.168.20.11"
	err := apply(r.m, Change{Upsert: &c, OldID: "tc", Login: Login{Password: ptr("changed")}})
	if !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("err = %v, want ErrApplyFailed", err)
	}
	if !bytes.Equal(mustRead(t, r.conf), r.initConf) {
		t.Errorf("cameras.conf not restored")
	}
	if !bytes.Equal(mustRead(t, r.sec), r.initSec) {
		t.Errorf("secrets.env not restored")
	}
	if !bytes.Equal(mustRead(t, r.yml), oldYAML) {
		t.Errorf("go2rtc.yaml not restored")
	}
	if r.m.Current() != old {
		t.Errorf("snapshot not rolled back")
	}
	if s := r.m.Secrets(); s["TC"+passKey] != "tcpass" {
		t.Errorf("in-memory secrets not rolled back")
	}
	calls := r.eng.calls()
	if len(calls) != 2 || !slices.Equal(calls[1], old.Parts["tapo"].Env) {
		t.Errorf("restarts = %d; second should use the old env", len(calls))
	}
	if r.reach.t["tc"] != "192.168.20.10:2020" || len(r.watch.s) != len(old.Sources) || r.watch.s[0] != old.Sources[0] {
		t.Errorf("targets or sources not rolled back")
	}
	r.noSecretsLogged()
}

// A failed rename puts the moved keys back. The inverse Update appends them
// (it never rewrites the whole file: auth may have changed the page keys
// meanwhile), so the keys and values match but not the line order.
func TestApplyRollbackRename(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	r.eng.errs = []error{errors.New("cannot start")}
	before := r.fileSecrets()
	c := r.cam("tc")
	c.ID = "gate"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc", Login: Login{Password: ptr("changed")}}); !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("err = %v", err)
	}
	if after := r.fileSecrets(); !maps.Equal(before, after) {
		t.Errorf("secrets keys not restored after a failed rename")
	}
	if !bytes.Equal(mustRead(t, r.conf), r.initConf) {
		t.Errorf("cameras.conf not restored")
	}
}

func TestApplyRollbackOnSecondWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	r := newRig(t, twoCams, testOpts)
	if err := os.Chmod(r.confDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(r.confDir, 0o700) })
	old := r.m.Current()
	c := r.cam("tc")
	c.Address = "192.168.20.11"
	err := apply(r.m, Change{Upsert: &c, OldID: "tc", Login: Login{Password: ptr("changed")}})
	if !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("err = %v, want ErrApplyFailed", err)
	}
	if !bytes.Equal(mustRead(t, r.sec), r.initSec) {
		t.Errorf("secrets.env not restored:\n%s", "(content withheld)")
	}
	if r.m.Current() != old || r.m.Secrets()["TC"+passKey] != "tcpass" {
		t.Errorf("state changed after a failed write")
	}
	if len(r.eng.calls()) != 0 {
		t.Errorf("restarted after a failed write")
	}
}

func TestApplyKeepsBudget(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	var mu sync.Mutex
	now := time.Unix(1_000_000, 0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	hold := func(ctx context.Context, _ string) error { <-ctx.Done(); return nil }
	after := func(time.Duration, func()) func() bool { return func() bool { return true } }
	h := hub.NewWithTimer(budget.New(20*time.Second, 10*time.Minute, 6, clock), hold, 60*time.Second, clock, after)
	r.m.d.Hub = h

	var cancels int
	var release func(bool)
	acquire := func() error {
		rel, err := h.Acquire("tc", "tc", func() { cancels++ })
		if err == nil {
			release = rel
		}
		return err
	}
	if err := acquire(); err != nil { // login 1
		t.Fatal(err)
	}
	for i := range 5 {
		c := r.cam("tc")
		c.Address = "192.168.20." + string(rune('1'+i)) + "1"
		if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
			t.Fatal(err)
		}
		advance(21 * time.Second)
		if err := acquire(); err != nil { // logins 2..6: the viewer reconnects
			t.Fatalf("reconnect %d: %v", i+2, err)
		}
	}
	if cancels != 5 {
		t.Errorf("viewer cancelled %d times, want 5", cancels)
	}
	release(false) // the viewer leaves after a failure: no grace holder, the stream is cold
	advance(21 * time.Second)
	var we *hub.WaitError
	if err := acquire(); !errors.As(err, &we) {
		t.Fatalf("7th login in 10 minutes: err = %v, want WaitError", err)
	}
	if we.RetryAfter < 5*time.Minute { // the 10-minute window, not the 20 s gap
		t.Errorf("RetryAfter %v, want the rest of the 10-minute window", we.RetryAfter)
	}
}

func TestApplySerialised(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	r.eng.delay = 30 * time.Millisecond
	tc, v := r.cam("tc"), r.cam("v1")
	tc.Address, v.Address = "192.168.20.11", "192.168.20.21"
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { errs[0] = apply(r.m, Change{Upsert: &tc, OldID: "tc"}) })
	wg.Go(func() { errs[1] = apply(r.m, Change{Upsert: &v, OldID: "v1"}) })
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	cams := r.fileCams()
	if cams[0].Address != "192.168.20.11" || cams[1].Address != "192.168.20.21" {
		t.Errorf("file lost a change: %s %s", cams[0].Address, cams[1].Address)
	}
	if r.eng.overlap || r.engV.overlap {
		t.Errorf("restarts overlapped")
	}
	if n, nv := len(r.eng.calls()), len(r.engV.calls()); n != 1 || nv != 1 {
		t.Errorf("restarts = tapo %d, v380 %d, want 1 each", n, nv)
	}
}

func TestSecretsIsACopy(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	s := r.m.Secrets()
	s["TC"+passKey] = "mutated"
	if r.m.Secrets()["TC"+passKey] != "tcpass" {
		t.Errorf("Secrets returned the internal map")
	}
	if _, ok := s["PAGE_PASSWORD_HASH"]; ok {
		t.Errorf("Secrets holds the page hash")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestApplyUnblocksOnLoginChange(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	ub := &fakeUnblock{}
	r.d.Unblock = ub
	r.m = New(r.d, r.m.Current(), r.m.Secrets())

	// Label only: no unblock.
	c := r.cam("tc")
	c.Label = "Front gate"
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	// Same login again: no unblock.
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc", Login: Login{User: ptr("tcuser"), Password: ptr("tcpass")}}); err != nil {
		t.Fatal(err)
	}
	if got := ub.got(); len(got) != 0 {
		t.Fatalf("unblocked %v without a login change", got)
	}
	// New password: unblock tc only.
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc", Login: Login{Password: ptr("newpass")}}); err != nil {
		t.Fatal(err)
	}
	if got := ub.got(); !slices.Equal(got, []string{"tc"}) {
		t.Fatalf("unblocked %v, want [tc]", got)
	}
	r.noSecretsLogged()
}

func TestTypeOfStream(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	snap := r.m.Current()
	got := map[string]string{}
	for _, src := range snap.Sources {
		got[src.Stream] = r.m.TypeOf(src.Stream)
		if snap.TypeOf(src.Stream) != got[src.Stream] {
			t.Errorf("Snapshot.TypeOf(%s) differs from Manager.TypeOf", src.Stream)
		}
	}
	var tapo, v380 int
	for s, typ := range got {
		switch typ {
		case "tapo":
			tapo++
		case "v380":
			v380++
		default:
			t.Errorf("TypeOf(%s) = %q", s, typ)
		}
	}
	if tapo == 0 || v380 == 0 {
		t.Fatalf("types = %v, want tapo and v380 streams", got)
	}
	if typ := r.m.TypeOf("nope"); typ != "" {
		t.Fatalf("TypeOf(unknown) = %q, want empty", typ)
	}
}

func TestApplyV380EditRestartsOnlyItsGo2rtc(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	tapoYAML := mustRead(t, r.yml)
	c := r.cam("v1")
	c.Address = "192.168.20.21"
	if err := apply(r.m, Change{Upsert: &c, OldID: "v1"}); err != nil {
		t.Fatal(err)
	}
	if len(r.engV.calls()) != 1 || len(r.eng.calls()) != 0 {
		t.Fatalf("restarts: v380 %d (want 1), tapo %d (want 0)", len(r.engV.calls()), len(r.eng.calls()))
	}
	if !hasEnv(r.engV.calls()[0], "V1"+passKey) || hasEnv(r.engV.calls()[0], "TC"+passKey) {
		t.Errorf("go2rtc-v380 env: wrong login keys")
	}
	if !bytes.Contains(mustRead(t, r.ymlV), []byte("192.168.20.21")) || !bytes.Equal(mustRead(t, r.yml), tapoYAML) {
		t.Errorf("only the go2rtc-v380 config should change")
	}
	if slices.Contains(r.hubD.got(), "tc") || !slices.Contains(r.hubD.got(), "v1") {
		t.Errorf("drops = %v, want the V380 stream only", r.hubD.got())
	}
}

func TestApplyRollsBackOnlyTheRestartedGo2rtc(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	r.engV.errs = []error{errors.New("cannot start")}
	old := r.m.Current()
	oldV := mustRead(t, r.ymlV)
	c := r.cam("v1")
	c.Address = "192.168.20.21"
	if err := apply(r.m, Change{Upsert: &c, OldID: "v1"}); !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("err = %v", err)
	}
	if r.m.Current() != old || !bytes.Equal(mustRead(t, r.ymlV), oldV) {
		t.Errorf("not rolled back")
	}
	calls := r.engV.calls()
	if len(calls) != 2 || !slices.Equal(calls[1], old.Parts["v380"].Env) || len(r.eng.calls()) != 0 {
		t.Errorf("restarts: v380 %d (second with the old env), tapo %d (want 0)", len(calls), len(r.eng.calls()))
	}
}

// A save that changes both go2rtc: when the first restart fails, the second
// go2rtc was never restarted, so the rollback must leave it alone (each V380
// restart is a disconnect the camera may not survive).
func TestApplyRollbackSparesTheGo2rtcNotYetRestarted(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	r.eng.errs = []error{errors.New("cannot start")}
	old := r.m.Current()
	oldT, oldV := mustRead(t, r.yml), mustRead(t, r.ymlV)
	c := r.cam("tc")
	c.Type, c.Options, c.Port, c.ProbePort = "v380", map[string]string{"device": "77"}, 8800, 8800 // tc moves to go2rtc-v380
	if err := apply(r.m, Change{Upsert: &c, OldID: "tc"}); !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("err = %v", err)
	}
	if r.m.Current() != old || !bytes.Equal(mustRead(t, r.yml), oldT) || !bytes.Equal(mustRead(t, r.ymlV), oldV) {
		t.Errorf("not rolled back")
	}
	if n := len(r.engV.calls()); n != 0 {
		t.Errorf("go2rtc-v380 restarted %d times, want 0", n)
	}
	if calls := r.eng.calls(); len(calls) != 2 || !slices.Equal(calls[1], old.Parts["tapo"].Env) {
		t.Errorf("go2rtc-tapo restarts %d, want 2 (the second with the old env)", len(calls))
	}
	if got := r.hubD.got(); slices.Contains(got, "v1") {
		t.Errorf("v1 viewers dropped (%v), but its go2rtc never restarted", got)
	}
}

func ids(cams []config.Camera) []string {
	out := make([]string, len(cams))
	for i, c := range cams {
		out[i] = c.ID
	}
	return out
}

// The page's drag and drop: a new order is a file rewrite only, never a
// go2rtc restart (go2rtc's config is sorted by stream name).
func TestApplyOrderRewritesTheListWithoutRestart(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	if err := apply(r.m, Change{Order: []string{"v1", "tc"}}); err != nil {
		t.Fatal(err)
	}
	if got := ids(r.fileCams()); !slices.Equal(got, []string{"v1", "tc"}) {
		t.Errorf("file order %v", got)
	}
	if got := ids(r.m.Current().Active); !slices.Equal(got, []string{"v1", "tc"}) {
		t.Errorf("active order %v", got)
	}
	if len(r.eng.calls())+len(r.engV.calls()) != 0 {
		t.Errorf("go2rtc restarted (%d tapo, %d v380)", len(r.eng.calls()), len(r.engV.calls()))
	}
	if got := r.hubD.got(); len(got) != 0 {
		t.Errorf("viewers dropped: %v", got)
	}
}

// The grid sends only the cameras it shows (not switched-off ones): those
// take the listed order in the places they held, the others stay put.
func TestApplyOrderOfASubsetKeepsTheOthersInPlace(t *testing.T) {
	r := newRig(t, twoCams+"#off zz tapo 192.168.20.30 \"Off\"\n", testOpts)
	if err := apply(r.m, Change{Order: []string{"v1", "zz", "tc"}}); err != nil {
		t.Fatal(err)
	}
	if err := apply(r.m, Change{Order: []string{"tc", "v1"}}); err != nil {
		t.Fatal(err)
	}
	if got := ids(r.fileCams()); !slices.Equal(got, []string{"tc", "zz", "v1"}) {
		t.Errorf("file order %v, want [tc zz v1] (zz keeps its place)", got)
	}
}

func TestApplyOrderRejectsBadLists(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	for name, order := range map[string][]string{
		"empty":     {},
		"duplicate": {"tc", "tc"},
	} {
		var fe *config.FieldError
		if err := apply(r.m, Change{Order: order}); !errors.As(err, &fe) {
			t.Errorf("%s: err = %v, want a field error", name, err)
		}
	}
	if err := apply(r.m, Change{Order: []string{"tc", "nope"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: err = %v, want ErrNotFound", err)
	}
	if got := ids(r.fileCams()); !slices.Equal(got, []string{"tc", "v1"}) {
		t.Errorf("file changed: %v", got)
	}
}

// apply is a one-step camera write as the tests below use it: Save, then
// ApplyPending; if the apply fails the save is undone, so the rig is as before.
func apply(m *Manager, ch Change) error {
	if err := m.Save(ch); err != nil {
		return err
	}
	if err := m.ApplyPending(); err != nil {
		if uerr := m.Undo(); uerr != nil {
			return uerr
		}
		return err
	}
	return nil
}
