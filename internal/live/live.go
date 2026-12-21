// Package live owns everything derived from the camera list (one Snapshot)
// and applies Settings-page changes to it while the gateway runs: validate,
// write secrets.env and cameras.conf, swap the snapshot, restart a go2rtc
// only if its config or env changed, and roll everything back if that fails.
//
// Each camera type has its own go2rtc (Deps.Engines), so a save that touches
// only Tapo cameras never cuts the V380 connections, and the other way round
// (docs/superpowers/specs/2026-12-20-go2rtc-split-design.md).
//
// The hub, the login budget and the guard are not part of a snapshot: they
// live through every reload, so a save can never get past the budget.
package live

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cctv-viewer/internal/atomicfile"
	"cctv-viewer/internal/config"
	"cctv-viewer/internal/go2rtcconf"
	"cctv-viewer/internal/secrets"
)

// pageKeys are the page login keys: never in go2rtc's env, never held here.
var pageKeys = []string{"PAGE_PASSWORD_HASH", "SESSION_KEY"}

// readyTimeout bounds Deps.Ready after a go2rtc restart.
const readyTimeout = 5 * time.Second

// Part is what one go2rtc (one camera type) gets from a snapshot.
type Part struct {
	Sources []go2rtcconf.StreamSource // this type's active streams, config order
	YAML    []byte
	Env     []string // base minus page keys, plus this type's active login keys
}

// Snapshot is everything derived from one camera list. It is never changed
// after Build; a reload swaps in a new one.
type Snapshot struct {
	Cams     []config.Camera           // all, file order, disabled included
	Active   []config.Camera           // enabled and with a login: what go2rtc gets
	Sources  []go2rtcconf.StreamSource // every active stream, config order
	Parts    map[string]*Part          // camera type -> its go2rtc's part; one per Build option, even if empty
	Stream   map[string]string         // stream -> camera id, Active only
	Comments bool                      // cameras.conf still has hand-written comments (set by the caller)
}

// Build derives a snapshot. opts has one go2rtc per camera type. A camera is
// active if it is enabled and has its login keys in sec; an active camera
// needs an entry for its type, and an active V380 needs that entry's
// DecoderBin.
func Build(cams []config.Camera, sec map[string]string, base []string, opts map[string]go2rtcconf.Options) (*Snapshot, error) {
	s := &Snapshot{Cams: slices.Clone(cams), Stream: map[string]string{}, Parts: map[string]*Part{}}
	byType := map[string][]config.Camera{}
	for _, c := range cams {
		if !c.Enabled || !secrets.HasLogin(sec, c) {
			continue
		}
		o, ok := opts[c.Type]
		if !ok {
			return nil, fmt.Errorf("camera %s: no go2rtc for type %q", c.ID, c.Type)
		}
		if c.Type == "v380" && o.DecoderBin == "" {
			return nil, fmt.Errorf("camera %s is a V380: the V380 decoder is required", c.ID)
		}
		s.Active = append(s.Active, c)
		byType[c.Type] = append(byType[c.Type], c)
		for _, st := range c.Streams() {
			s.Stream[st.Name] = c.ID
		}
		srcs, err := go2rtcconf.Sources([]config.Camera{c}, o)
		if err != nil {
			return nil, err
		}
		s.Sources = append(s.Sources, srcs...)
	}
	for t, o := range opts {
		p := &Part{Env: Env(base, sec, byType[t])}
		var err error
		if p.Sources, err = go2rtcconf.Sources(byType[t], o); err != nil {
			return nil, err
		}
		if p.YAML, err = go2rtcconf.Render(p.Sources, o); err != nil {
			return nil, err
		}
		s.Parts[t] = p
	}
	return s, nil
}

// TypeNames returns the snapshot's go2rtc names (camera types), sorted.
func (s *Snapshot) TypeNames() []string { return slices.Sorted(maps.Keys(s.Parts)) }

// Env is go2rtc's environment: base without the page keys, plus only the
// login keys of cams (sorted).
func Env(base []string, sec map[string]string, cams []config.Camera) []string {
	allowed := map[string]bool{}
	for _, c := range cams {
		p := config.EnvPrefix(c.ID)
		allowed[p+"_USER"] = true
		allowed[p+"_PASS"] = true
	}
	var env []string
	for _, e := range base {
		k, _, _ := strings.Cut(e, "=")
		if !slices.Contains(pageKeys, k) {
			env = append(env, e)
		}
	}
	for _, e := range secrets.Environ(sec) {
		k, _, _ := strings.Cut(e, "=")
		if allowed[k] {
			env = append(env, e)
		}
	}
	return env
}

// Targets maps each camera to the host:port its reach probe connects to.
func Targets(cams []config.Camera) map[string]string {
	t := map[string]string{}
	for _, c := range cams {
		t[c.ID] = net.JoinHostPort(c.Address, strconv.Itoa(c.ProbePort))
	}
	return t
}

// Targets returns the reach probe targets of the active cameras.
func (s *Snapshot) Targets() map[string]string { return Targets(s.Active) }

// Engine restarts go2rtc with a new env; it re-reads go2rtc.yaml on start.
type Engine interface{ Restart(env []string) error }

// Unblocker clears a camera's login-rejected block (hub).
type Unblocker interface{ Unblock(camera string) }

// Dropper ends a stream's viewers (hub) or upstream (proxy).
type Dropper interface{ Drop(stream string) }

// EngineDeps is one go2rtc: the one for a camera type.
type EngineDeps struct {
	Opts     go2rtcconf.Options // for v380: DecoderBin "" means no V380 may be enabled
	YAMLPath string
	Engine   Engine
	// Ready (optional) waits until the restarted go2rtc answers. Apply
	// gives it a 5 s deadline; an error counts as a failed restart.
	Ready func(ctx context.Context) error
}

type Deps struct {
	ConfPath, SecPath string
	Engines           map[string]*EngineDeps // camera type -> its go2rtc
	BaseEnv           []string
	Hub, Proxy        Dropper
	// Unblock (optional, nil-safe) clears a camera's login block when a save
	// changes that camera's login, so the new login is tried once (still
	// within the hub's login budget).
	Unblock Unblocker
	Reach   interface{ SetTargets(map[string]string) }
	Watch   interface {
		SetSources([]go2rtcconf.StreamSource)
	}
	Logf func(string, ...any)
}

// Opts returns the Build options: one go2rtc per camera type.
func (d *Deps) Opts() map[string]go2rtcconf.Options {
	o := map[string]go2rtcconf.Options{}
	for t, e := range d.Engines {
		o[t] = e.Opts
	}
	return o
}

// Login holds submitted login values; nil keeps the stored value. User is
// a Tapo's _USER key (a V380's user is its user= option, not a secret).
type Login struct{ User, Password *string }

// Enable switches a camera on or off.
type Enable struct {
	ID string
	On bool
}

// Change is one Settings save. Exactly one of Upsert, Delete, Enable and
// Order is set.
type Change struct {
	Upsert *config.Camera // the camera as it should be
	OldID  string         // with Upsert: "" for a new camera, else the id being edited (a rename if it differs)
	Login  Login          // with Upsert
	Delete string         // id to remove, with its login keys
	Enable *Enable
	// Order: camera ids in their new order (the page's drag and drop). The
	// listed cameras take this order in the places they held; the others
	// stay where they are. Only cameras.conf changes: go2rtc's config is
	// sorted by stream name, so no restart.
	Order []string
}

var (
	// ErrApplyFailed: writing the files or restarting go2rtc failed; the
	// previous state was put back (server: 500).
	ErrApplyFailed = errors.New("apply_failed")
	// ErrNotFound: the change names a camera id that does not exist (server: 404).
	ErrNotFound = errors.New("not_found")
)

type Manager struct {
	d   Deps
	mu  sync.Mutex // one Save, ApplyPending or Undo at a time
	cur atomic.Pointer[Snapshot]

	secMu sync.RWMutex
	sec   map[string]string // camera keys go2rtc runs with (page keys left out)

	// The saved state: what is on disk. It differs from the running one
	// (cur, sec) while changes are pending (Save without ApplyPending).
	savedMu   sync.RWMutex
	savedCams []config.Camera
	savedSec  map[string]string
	comments  bool // cameras.conf still has hand-written comments

	appliedConf []byte // cameras.conf as it was when last applied (Undo writes it back); guarded by mu

	// viewMu is held for writing while the saved and the running state
	// change together, and for reading by View and Pending, so a reader
	// never sees one changed and not the other. Lock order: mu, viewMu,
	// then savedMu or secMu.
	viewMu sync.RWMutex
}

// New takes the snapshot built at start (with Comments set by the caller)
// and the secrets it was built from.
func New(d Deps, s *Snapshot, sec map[string]string) *Manager {
	if d.Logf == nil {
		d.Logf = func(string, ...any) {}
	}
	m := &Manager{d: d, sec: withoutPageKeys(sec)}
	m.cur.Store(s)
	m.setSaved(s.Cams, m.sec, s.Comments)
	if b, err := os.ReadFile(d.ConfPath); err == nil {
		m.appliedConf = b
	}
	return m
}

func withoutPageKeys(sec map[string]string) map[string]string {
	out := maps.Clone(sec)
	if out == nil {
		out = map[string]string{}
	}
	for _, k := range pageKeys {
		delete(out, k)
	}
	return out
}

// Current is the snapshot in use. Callers must not change it.
func (m *Manager) Current() *Snapshot { return m.cur.Load() }

// Secrets returns a copy of the camera login keys, for HasLogin.
func (m *Manager) Secrets() map[string]string {
	m.secMu.RLock()
	defer m.secMu.RUnlock()
	return maps.Clone(m.sec)
}

// HasDecoder reports whether V380 cameras can be enabled.
func (m *Manager) HasDecoder() bool {
	e := m.d.Engines["v380"]
	return e != nil && e.Opts.DecoderBin != ""
}

// Lookup maps a stream to its camera in the current snapshot (a hub.StreamLookup).
func (m *Manager) Lookup(stream string) (string, bool) {
	id, ok := m.Current().Stream[stream]
	return id, ok
}

// TypeOf returns the type of the camera that stream belongs to ("" if none)
// in the current snapshot.
func (m *Manager) TypeOf(stream string) string { return m.Current().TypeOf(stream) }

// TypeOf returns the type of the camera that stream belongs to ("" if none).
func (s *Snapshot) TypeOf(stream string) string {
	id, ok := s.Stream[stream]
	if !ok {
		return ""
	}
	for _, c := range s.Cams {
		if c.ID == id {
			return c.Type
		}
	}
	return ""
}

func (m *Manager) swap(s *Snapshot, sec map[string]string) {
	m.secMu.Lock()
	m.sec = sec
	m.secMu.Unlock()
	m.cur.Store(s)
	if m.d.Reach != nil {
		m.d.Reach.SetTargets(s.Targets())
	}
	if m.d.Watch != nil {
		m.d.Watch.SetSources(s.Sources)
	}
}

// drop ends the viewers and upstreams of srcs: their go2rtc is restarting.
func (m *Manager) drop(srcs []go2rtcconf.StreamSource) {
	for _, src := range srcs {
		if m.d.Hub != nil {
			m.d.Hub.Drop(src.Stream)
		}
		if m.d.Proxy != nil {
			m.d.Proxy.Drop(src.Stream)
		}
	}
}

// restart restarts the go2rtc of camera type t with env and waits for Ready.
func (m *Manager) restart(t string, env []string) error {
	e := m.d.Engines[t]
	if err := e.Engine.Restart(env); err != nil {
		return err
	}
	if e.Ready == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
	defer cancel()
	return e.Ready(ctx)
}

// changedTypes are the go2rtc (camera types) whose config or env differ.
func changedTypes(from, to *Snapshot) []string {
	var out []string
	for _, t := range to.TypeNames() {
		a, b := from.Parts[t], to.Parts[t]
		if a == nil || !bytes.Equal(a.YAML, b.YAML) || !slices.Equal(a.Env, b.Env) {
			out = append(out, t)
		}
	}
	return out
}

func go2rtcNames(types []string) string {
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = "go2rtc-" + t
	}
	return strings.Join(names, " and ")
}

// Save validates ch against the saved camera list and writes secrets.env and
// cameras.conf. The running state (go2rtc, the grid) takes the change at once
// only if that needs no go2rtc restart; otherwise the change is pending until
// ApplyPending. An order change always reaches the running state at once
// (go2rtc's config is sorted by stream name, so it never needs a restart).
func (m *Manager) Save(ch Change) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	savedCams, savedSec := m.Saved()
	run, runSec := m.Current(), m.Secrets()
	order := ch.Order
	if order != nil {
		// The grid lists running cameras, Settings saved ones: a camera
		// whose removal (or rename) is pending is only in the first, a new
		// one only in the second. Each list takes the ids it has.
		var keep []string
		for _, id := range order {
			switch {
			case hasCam(savedCams, id):
				keep = append(keep, id)
			case !hasCam(run.Cams, id):
				return ErrNotFound
			}
		}
		if len(keep) == 0 && len(order) > 0 {
			keep = camIDs(savedCams) // nothing saved to move: keep the saved order
		}
		ch.Order = keep
	}
	cams, newSec, action, err := savedCams, savedSec, "reorder", error(nil)
	if ch.Order == nil || len(ch.Order) > 0 {
		cams, newSec, action, err = m.plan(ch, savedCams, savedSec)
		if err != nil {
			return err
		}
	}
	snap, err := Build(cams, newSec, m.d.BaseEnv, m.d.Opts())
	if err != nil {
		m.d.Logf("settings: %s: cannot build the go2rtc config: %v", action, err)
		return ErrApplyFailed
	}
	if err := m.writeDisk(action, savedSec, cams, newSec); err != nil {
		return err
	}
	m.viewMu.Lock() // the rest only touches memory
	defer m.viewMu.Unlock()
	m.setSaved(cams, newSec, false)

	if order != nil {
		var ids []string // the listed cameras that run (a pending new one doesn't yet)
		for _, id := range order {
			if slices.ContainsFunc(run.Cams, func(c config.Camera) bool { return c.ID == id }) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			if rc, _, _, err := m.plan(Change{Order: ids}, run.Cams, runSec); err == nil {
				if rs, err := Build(rc, runSec, m.d.BaseEnv, m.d.Opts()); err == nil {
					m.swap(rs, runSec)
					m.appliedConf = config.Format(rc)
					run = rs
				}
			}
		}
	}
	if changed := changedTypes(run, snap); len(changed) > 0 {
		m.d.Logf("settings: %s: saved, not applied yet (%s needs a restart)", action, go2rtcNames(changed))
		return nil
	}
	set, _ := diff(runSec, newSec)
	m.swap(snap, newSec)
	m.appliedConf = config.Format(cams)
	m.unblockChanged(snap.Cams, set)
	m.d.Logf("settings: %s: saved, no go2rtc restart needed", action)
	return nil
}

// writeDisk writes the login keys that differ from fromSec, then cams to
// cameras.conf (the secrets go back if that fails).
func (m *Manager) writeDisk(action string, fromSec map[string]string, cams []config.Camera, toSec map[string]string) error {
	set, del := diff(fromSec, toSec)
	if len(set)+len(del) > 0 {
		if _, err := secrets.Update(m.d.SecPath, set, del); err != nil {
			m.d.Logf("settings: %s: cannot write the secrets file: %v", action, err)
			return ErrApplyFailed
		}
	}
	if err := atomicfile.Write(m.d.ConfPath, config.Format(cams)); err != nil {
		m.d.Logf("settings: %s: cannot write the camera list: %v", action, err)
		if iset, idel := diff(toSec, fromSec); len(iset)+len(idel) > 0 {
			if _, err := secrets.Update(m.d.SecPath, iset, idel); err != nil {
				m.d.Logf("settings: %s: cannot restore the camera logins in the secrets file: %v", action, err)
			}
		}
		return ErrApplyFailed
	}
	return nil
}

// ApplyPending makes the running state match the saved one, restarting each
// go2rtc whose config or logins changed, once. If a restart fails, the
// running state goes back (the restarted go2rtc with its old config) and the
// saved changes stay pending.
func (m *Manager) ApplyPending() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	const action = "apply"
	cams, newSec := m.Saved()
	old, oldSec := m.Current(), m.Secrets()
	if reflect.DeepEqual(old.Cams, cams) && maps.Equal(oldSec, newSec) {
		return nil // nothing pending
	}
	snap, err := Build(cams, newSec, m.d.BaseEnv, m.d.Opts())
	if err != nil {
		m.d.Logf("settings: %s: cannot build the go2rtc config: %v", action, err)
		return ErrApplyFailed
	}
	set, _ := diff(oldSec, newSec)
	changed := changedTypes(old, snap)
	if len(changed) == 0 {
		m.swapView(snap, newSec)
		m.appliedConf = config.Format(cams)
		m.unblockChanged(snap.Cams, set)
		return nil
	}

	restoreYAML := func(types []string) {
		for _, t := range types {
			if err := atomicfile.Write(m.d.Engines[t].YAMLPath, old.Parts[t].YAML); err != nil {
				m.d.Logf("settings: %s: cannot restore the go2rtc-%s config: %v", action, t, err)
			}
		}
	}
	for i, t := range changed {
		if err := atomicfile.Write(m.d.Engines[t].YAMLPath, snap.Parts[t].YAML); err != nil {
			m.d.Logf("settings: %s: cannot write the go2rtc-%s config: %v", action, t, err)
			restoreYAML(changed[:i])
			return ErrApplyFailed
		}
	}
	m.swapView(snap, newSec)
	m.d.Logf("settings: %s: restarting %s", action, go2rtcNames(changed))
	for i, t := range changed {
		m.drop(old.Parts[t].Sources) // that go2rtc's streams end with its restart
		err := m.restart(t, snap.Parts[t].Env)
		if err == nil {
			continue
		}
		m.d.Logf("settings: %s: go2rtc-%s restart failed (%v); going back to the running config", action, t, err)
		restoreYAML(changed)
		m.swapView(old, oldSec)
		ok := true
		// Only the go2rtc already restarted go back: the others still run
		// the old config, and a needless restart cuts their cameras.
		for _, t := range changed[:i+1] {
			m.drop(snap.Parts[t].Sources)
			if err := m.restart(t, old.Parts[t].Env); err != nil {
				ok = false
				m.d.Logf("settings: %s: go2rtc-%s restart with the previous config failed: %v", action, t, err)
			}
		}
		if ok {
			m.d.Logf("settings: %s: rolled back to the previous config", action)
		}
		return ErrApplyFailed
	}
	m.appliedConf = config.Format(cams)
	m.unblockChanged(snap.Cams, set)
	return nil
}

// Undo drops the pending changes: cameras.conf and the changed login keys go
// back to what runs (page keys and other keys are never touched).
func (m *Manager) Undo() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	run, runSec := m.Current(), m.Secrets()
	_, savedSec := m.Saved()
	set, del := diff(savedSec, runSec)
	if len(set)+len(del) > 0 {
		if _, err := secrets.Update(m.d.SecPath, set, del); err != nil {
			m.d.Logf("settings: undo: cannot write the secrets file: %v", err)
			return ErrApplyFailed
		}
	}
	conf := m.appliedConf
	if conf == nil {
		conf = config.Format(run.Cams)
	}
	if err := atomicfile.Write(m.d.ConfPath, conf); err != nil {
		m.d.Logf("settings: undo: cannot write the camera list: %v", err)
		if iset, idel := diff(runSec, savedSec); len(iset)+len(idel) > 0 {
			if _, err := secrets.Update(m.d.SecPath, iset, idel); err != nil {
				m.d.Logf("settings: undo: cannot restore the secrets file: %v", err)
			}
		}
		return ErrApplyFailed
	}
	m.viewMu.Lock()
	m.setSaved(run.Cams, runSec, config.HasComments(conf))
	m.viewMu.Unlock()
	m.d.Logf("settings: undo: back to the running camera list")
	return nil
}

// Pending is how the saved camera list differs from what runs.
type Pending struct {
	Count   int
	Cameras map[string]string // id -> "new" | "changed" | "removed"
	Removed []config.Camera   // the running cameras the saved list no longer has
}

// Pending compares the saved list (and logins) with the running one. Order
// is not a difference: it always reaches the running state at once.
func (m *Manager) Pending() Pending {
	m.viewMu.RLock()
	defer m.viewMu.RUnlock()
	return m.pending()
}

func (m *Manager) pending() Pending {
	saved, savedSec := m.Saved()
	run, runSec := m.Current().Cams, m.Secrets()
	p := Pending{Cameras: map[string]string{}}
	login := func(sec map[string]string, id string) [2]string {
		k := config.EnvPrefix(id)
		return [2]string{sec[k+"_USER"], sec[k+"_PASS"]}
	}
	byID := map[string]config.Camera{}
	for _, c := range run {
		byID[c.ID] = c
	}
	for _, c := range saved {
		r, ok := byID[c.ID]
		switch {
		case !ok:
			p.Cameras[c.ID] = "new"
		case !reflect.DeepEqual(r, c) || login(runSec, c.ID) != login(savedSec, c.ID):
			p.Cameras[c.ID] = "changed"
		}
		delete(byID, c.ID)
	}
	for _, c := range run {
		if _, gone := byID[c.ID]; gone {
			p.Cameras[c.ID] = "removed"
			p.Removed = append(p.Removed, c)
		}
	}
	p.Count = len(p.Cameras)
	return p
}

// Saved returns copies of the saved camera list and login keys (page keys
// left out): what is on disk.
func (m *Manager) Saved() ([]config.Camera, map[string]string) {
	m.savedMu.RLock()
	defer m.savedMu.RUnlock()
	return slices.Clone(m.savedCams), maps.Clone(m.savedSec)
}

// Comments reports whether cameras.conf still has hand-written comments.
func (m *Manager) Comments() bool {
	m.savedMu.RLock()
	defer m.savedMu.RUnlock()
	return m.comments
}

func (m *Manager) setSaved(cams []config.Camera, sec map[string]string, comments bool) {
	m.savedMu.Lock()
	m.savedCams, m.savedSec, m.comments = slices.Clone(cams), maps.Clone(sec), comments
	m.savedMu.Unlock()
}

// unblockChanged clears the login block of every camera whose login keys were
// set or changed by a successful save (set: the secrets keys written).
func (m *Manager) unblockChanged(cams []config.Camera, set map[string]string) {
	if m.d.Unblock == nil {
		return
	}
	for _, c := range cams {
		p := config.EnvPrefix(c.ID)
		_, u := set[p+"_USER"]
		_, w := set[p+"_PASS"]
		if u || w {
			m.d.Unblock.Unblock(c.ID)
		}
	}
}

// diff returns the edits that turn from into to: keys to set (new or
// changed) and keys to delete.
func diff(from, to map[string]string) (set map[string]string, del []string) {
	set = map[string]string{}
	for k, v := range to {
		if ov, ok := from[k]; !ok || ov != v {
			set[k] = v
		}
	}
	for k := range from {
		if _, ok := to[k]; !ok {
			del = append(del, k)
		}
	}
	slices.Sort(del)
	return set, del
}

func fieldErr(field, msg string) error { return &config.FieldError{Field: field, Msg: msg} }

// plan builds the new camera list and secrets for ch and validates them.
// action names the change for the log (ids only).
func (m *Manager) plan(ch Change, cur []config.Camera, sec map[string]string) (cams []config.Camera, newSec map[string]string, action string, err error) {
	n := 0
	for _, set := range []bool{ch.Upsert != nil, ch.Delete != "", ch.Enable != nil, ch.Order != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return nil, nil, "", fieldErr("change", "a change must be exactly one of: save, delete, switch on/off, reorder")
	}
	if ch.Upsert == nil && (ch.OldID != "" || ch.Login.User != nil || ch.Login.Password != nil) {
		return nil, nil, "", fieldErr("change", "a login or old id goes only with a saved camera")
	}
	find := func(id string) int {
		return slices.IndexFunc(cur, func(c config.Camera) bool { return c.ID == id })
	}
	cams = slices.Clone(cur)
	newSec = maps.Clone(sec)
	if newSec == nil {
		newSec = map[string]string{}
	}

	switch {
	case ch.Order != nil:
		if len(ch.Order) == 0 {
			return nil, nil, "", fieldErr("order", "the order lists no camera")
		}
		var slots []int
		seen := map[string]bool{}
		for _, id := range ch.Order {
			if seen[id] {
				return nil, nil, "", fieldErr("order", "the order lists a camera twice")
			}
			seen[id] = true
			i := find(id)
			if i < 0 {
				return nil, nil, "", ErrNotFound
			}
			slots = append(slots, i)
		}
		slices.Sort(slots)
		for k, id := range ch.Order {
			cams[slots[k]] = cur[find(id)]
		}
		return cams, newSec, "reorder", nil

	case ch.Delete != "":
		i := find(ch.Delete)
		if i < 0 {
			return nil, nil, "", ErrNotFound
		}
		cams = slices.Delete(cams, i, i+1)
		p := config.EnvPrefix(ch.Delete)
		delete(newSec, p+"_USER")
		delete(newSec, p+"_PASS")
		return cams, newSec, "delete " + ch.Delete, nil

	case ch.Enable != nil:
		i := find(ch.Enable.ID)
		if i < 0 {
			return nil, nil, "", ErrNotFound
		}
		c := cams[i]
		c.Enabled = ch.Enable.On
		cams[i] = c
		action = "switch off " + c.ID
		if c.Enabled {
			action = "switch on " + c.ID
			if !cur[i].Enabled && !secrets.HasLogin(newSec, c) {
				return nil, nil, "", fieldErr("password", "the camera needs a login before it can be switched on")
			}
			if err := m.checkDecoder(c); err != nil {
				return nil, nil, "", err
			}
		}
		return cams, newSec, action, nil
	}

	// Upsert.
	var old *config.Camera
	i := -1
	if ch.OldID != "" {
		if i = find(ch.OldID); i < 0 {
			return nil, nil, "", ErrNotFound
		}
		old = &cur[i]
	}
	c := normalize(*ch.Upsert, old)
	if err := config.Validate(c); err != nil {
		return nil, nil, "", err
	}
	if j := find(c.ID); j >= 0 && j != i {
		return nil, nil, "", fieldErr("id", "another camera already has this id")
	}
	switch {
	case old == nil:
		action = "add " + c.ID
	case old.ID != c.ID:
		action = "rename " + old.ID + " to " + c.ID
	default:
		action = "edit " + c.ID
	}

	p := config.EnvPrefix(c.ID)
	if old != nil && old.ID != c.ID { // the login keys move with a rename
		op := config.EnvPrefix(old.ID)
		for _, s := range []string{"_USER", "_PASS"} {
			if v, ok := newSec[op+s]; ok {
				newSec[p+s] = v
			} else {
				delete(newSec, p+s)
			}
			delete(newSec, op+s)
		}
	}
	for _, l := range []struct {
		field string
		v     *string
	}{{"user", ch.Login.User}, {"password", ch.Login.Password}} {
		if l.v != nil && (*l.v == "" || strings.ContainsAny(*l.v, "\r\n")) {
			return nil, nil, "", fieldErr(l.field, l.field+" must not be empty or contain a line break")
		}
	}
	if old == nil {
		if c.Type == "tapo" && ch.Login.User == nil {
			return nil, nil, "", fieldErr("user", "a new Tapo camera needs a user")
		}
		if ch.Login.Password == nil {
			return nil, nil, "", fieldErr("password", "a new camera needs a password")
		}
	}
	if ch.Login.User != nil && c.Type == "tapo" {
		newSec[p+"_USER"] = *ch.Login.User
	}
	if ch.Login.Password != nil {
		newSec[p+"_PASS"] = *ch.Login.Password
	}
	if c.Enabled && old != nil && !old.Enabled && !secrets.HasLogin(newSec, c) {
		return nil, nil, "", fieldErr("password", "the camera needs a login before it can be switched on")
	}
	if c.Enabled {
		if err := m.checkDecoder(c); err != nil {
			return nil, nil, "", err
		}
	}
	if old == nil {
		cams = append(cams, c)
	} else {
		cams[i] = c
	}
	// Read the list back as the next start would, so the snapshot holds
	// exactly what the file says (defaults filled in) and a list that would
	// not load is never written.
	parsed, err := config.Parse(bytes.NewReader(config.Format(cams)))
	if err != nil {
		var fe *config.FieldError
		if errors.As(err, &fe) {
			return nil, nil, "", fe
		}
		return nil, nil, "", fieldErr("id", "the camera line would not load")
	}
	return parsed, newSec, action, nil
}

func (m *Manager) checkDecoder(c config.Camera) error {
	if c.Type == "v380" && !m.HasDecoder() {
		return fieldErr("type", "V380 cameras need the V380 decoder, which this gateway was started without")
	}
	return nil
}

// allowedOptions are the Options a saved camera keeps (port and probe are
// fields, not options).
var allowedOptions = map[string][]string{
	"tapo": {"quality"},
	"v380": {"device", "user", "lens"},
}

// normalize copies c's options, keeping only those its type knows, and keeps
// a V380's custom user= when the form (which does not show it) leaves it out.
func normalize(c config.Camera, old *config.Camera) config.Camera {
	opts := map[string]string{}
	for _, k := range allowedOptions[c.Type] {
		if v := c.Options[k]; v != "" {
			opts[k] = v
		}
	}
	if c.Type == "v380" && opts["user"] == "" && old != nil && old.Type == "v380" {
		if u := old.Options["user"]; u != "" && u != old.Options["device"] {
			opts["user"] = u
		}
	}
	c.Options = opts
	return c
}

func hasCam(cams []config.Camera, id string) bool {
	return slices.ContainsFunc(cams, func(c config.Camera) bool { return c.ID == id })
}

func camIDs(cams []config.Camera) []string {
	ids := make([]string, len(cams))
	for i, c := range cams {
		ids[i] = c.ID
	}
	return ids
}

// View is the saved camera list, its login keys, whether cameras.conf has
// comments, and what is pending: one consistent reading for the Settings page.
func (m *Manager) View() ([]config.Camera, map[string]string, bool, Pending) {
	m.viewMu.RLock()
	defer m.viewMu.RUnlock()
	cams, sec := m.Saved()
	return cams, sec, m.Comments(), m.pending()
}

// swapView is swap for a change of the running state alone (ApplyPending).
func (m *Manager) swapView(s *Snapshot, sec map[string]string) {
	m.viewMu.Lock()
	defer m.viewMu.Unlock()
	m.swap(s, sec)
}
