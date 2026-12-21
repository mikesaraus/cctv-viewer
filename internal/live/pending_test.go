package live

import (
	"errors"
	"os"
	"slices"
	"testing"

	"cctv-viewer/internal/config"
)

// newTapo is a new Tapo camera with a login, as the Settings form adds it.
func newTapo(id string) (Change, config.Camera) {
	c := config.Camera{ID: id, Type: "tapo", Address: "192.168.20.50", Label: "New " + id, Enabled: true, Options: map[string]string{}}
	return Change{Upsert: &c, Login: Login{User: ptr("u" + id), Password: ptr("p" + id)}}, c
}

func runningIDs(m *Manager) []string {
	var ids []string
	for _, c := range m.Current().Cams {
		ids = append(ids, c.ID)
	}
	return ids
}

func fileIDs(r *rig) []string {
	var ids []string
	for _, c := range r.fileCams() {
		ids = append(ids, c.ID)
	}
	return ids
}

func TestSaveNewCameraIsPendingNoRestart(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	ch, _ := newTapo("t2")
	if err := r.m.Save(ch); err != nil {
		t.Fatal(err)
	}
	if n := len(r.eng.calls()) + len(r.engV.calls()); n != 0 {
		t.Fatalf("restarts: %d", n)
	}
	if got := fileIDs(r); !slices.Contains(got, "t2") {
		t.Fatalf("file %v", got)
	}
	if got := runningIDs(r.m); slices.Contains(got, "t2") {
		t.Fatalf("running already has t2: %v", got)
	}
	if p := r.m.Pending(); p.Count != 1 || p.Cameras["t2"] != "new" {
		t.Fatalf("pending %+v", p)
	}
	if cams, sec := r.m.Saved(); len(cams) != 3 || sec["T2"+passKey] != "pt2" {
		t.Fatalf("saved %d cams", len(cams))
	}
	r.noSecretsLogged()
}

func TestApplyPendingRestartsOnce(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	for _, id := range []string{"t2", "t3"} {
		ch, _ := newTapo(id)
		if err := r.m.Save(ch); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.m.ApplyPending(); err != nil {
		t.Fatal(err)
	}
	if n, nv := len(r.eng.calls()), len(r.engV.calls()); n != 1 || nv != 0 {
		t.Fatalf("restarts tapo %d v380 %d", n, nv)
	}
	if p := r.m.Pending(); p.Count != 0 {
		t.Fatalf("pending %+v", p)
	}
	if got := runningIDs(r.m); !slices.Contains(got, "t2") || !slices.Contains(got, "t3") {
		t.Fatalf("running %v", got)
	}
	if !hasEnv(r.m.Current().Parts["tapo"].Env, "T3"+passKey) {
		t.Fatal("go2rtc env lacks the new login")
	}
	// nothing pending: a second apply restarts nothing
	if err := r.m.ApplyPending(); err != nil || len(r.eng.calls()) != 1 {
		t.Fatalf("second apply: %v, %d restarts", err, len(r.eng.calls()))
	}
	r.noSecretsLogged()
}

func TestSaveLabelOnlyAppliesAtOnce(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	c := r.cam("tc")
	c.Label = "Renamed"
	if err := r.m.Save(Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	if r.m.Pending().Count != 0 || r.cam("tc").Label != "Renamed" || len(r.eng.calls()) != 0 {
		t.Fatalf("pending %+v label %q restarts %d", r.m.Pending(), r.cam("tc").Label, len(r.eng.calls()))
	}
	// with another change pending, a label edit waits too
	ch, _ := newTapo("t2")
	r.m.Save(ch)
	c = r.cam("tc")
	c.Label = "Again"
	if err := r.m.Save(Change{Upsert: &c, OldID: "tc"}); err != nil {
		t.Fatal(err)
	}
	if p := r.m.Pending(); p.Count != 2 || p.Cameras["tc"] != "changed" || r.cam("tc").Label != "Renamed" {
		t.Fatalf("pending %+v running label %q", p, r.cam("tc").Label)
	}
}

func TestOrderWhilePendingReordersRunning(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	ch, _ := newTapo("t2")
	r.m.Save(ch)
	if err := r.m.Save(Change{Order: []string{"t2", "v1", "tc"}}); err != nil {
		t.Fatal(err)
	}
	if got := runningIDs(r.m); !slices.Equal(got, []string{"v1", "tc"}) {
		t.Fatalf("running order %v", got)
	}
	if got := fileIDs(r); !slices.Equal(got, []string{"t2", "v1", "tc"}) {
		t.Fatalf("file order %v", got)
	}
	if p := r.m.Pending(); p.Count != 1 || len(r.eng.calls())+len(r.engV.calls()) != 0 {
		t.Fatalf("pending %+v restarts %d", p, len(r.eng.calls()))
	}
}

func TestUndoRestoresDiskAndLogins(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	if err := r.m.Save(Change{Delete: "tc"}); err != nil {
		t.Fatal(err)
	}
	if p := r.m.Pending(); p.Count != 1 || p.Cameras["tc"] != "removed" || len(p.Removed) != 1 || p.Removed[0].ID != "tc" {
		t.Fatalf("pending %+v", p)
	}
	if _, ok := r.fileSecrets()["TC"+passKey]; ok {
		t.Fatal("delete kept the login on disk")
	}
	if err := r.m.Undo(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.conf)
	if string(b) != string(r.initConf) {
		t.Fatalf("conf after undo:\n%s", b)
	}
	sec := r.fileSecrets()
	for k, v := range map[string]string{"TC" + userKey: "tcuser", "TC" + passKey: "tcpass", "PAGE_PASSWORD_HASH": "fakehash", "OTHER": "keep"} {
		if sec[k] != v {
			t.Errorf("secrets %s", k)
		}
	}
	if r.m.Pending().Count != 0 || len(r.eng.calls()) != 0 {
		t.Fatalf("pending %+v restarts %d", r.m.Pending(), len(r.eng.calls()))
	}
	r.noSecretsLogged()
}

func TestApplyPendingFailureKeepsDisk(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	ch, _ := newTapo("t2")
	r.m.Save(ch)
	r.eng.errs = []error{errors.New("boom")}
	if err := r.m.ApplyPending(); !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("err %v", err)
	}
	if got := runningIDs(r.m); slices.Contains(got, "t2") {
		t.Fatalf("running %v", got)
	}
	if !slices.Contains(fileIDs(r), "t2") || r.m.Pending().Count != 1 {
		t.Fatalf("file %v pending %+v", fileIDs(r), r.m.Pending())
	}
	// the restarted go2rtc went back to the old config
	if n := len(r.eng.calls()); n != 2 {
		t.Fatalf("restarts %d", n)
	}
	b, _ := os.ReadFile(r.yml)
	if string(b) != string(r.m.Current().Parts["tapo"].YAML) {
		t.Fatal("go2rtc-tapo yaml not restored")
	}
}

func TestPendingKinds(t *testing.T) {
	r := newRig(t, twoCams+"x1 tapo 192.168.20.60 \"Gone soon\"\n", testOpts)
	ch, _ := newTapo("t2")
	r.m.Save(ch)
	c := r.cam("tc")
	r.m.Save(Change{Upsert: &c, OldID: "tc", Login: Login{Password: ptr("newpass")}}) // login only
	r.m.Save(Change{Delete: "x1"})
	p := r.m.Pending()
	want := map[string]string{"t2": "new", "tc": "changed", "x1": "removed"}
	if p.Count != 3 || len(p.Cameras) != 3 {
		t.Fatalf("pending %+v", p)
	}
	for id, k := range want {
		if p.Cameras[id] != k {
			t.Errorf("%s: %q, want %q", id, p.Cameras[id], k)
		}
	}
	r.noSecretsLogged()
}

// The grid's Arrange sends the running cameras' ids: one whose removal is
// pending still runs, so it is in the list but not in the saved one.
func TestOrderWithPendingDeleteReordersRunning(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	if err := r.m.Save(Change{Delete: "tc"}); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Save(Change{Order: []string{"tc", "v1"}}); err != nil {
		t.Fatalf("order with a pending delete: %v", err)
	}
	if got := runningIDs(r.m); !slices.Equal(got, []string{"tc", "v1"}) {
		t.Fatalf("running order %v", got)
	}
	if got := fileIDs(r); !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("file order %v", got)
	}
	if p := r.m.Pending(); p.Count != 1 || p.Cameras["tc"] != "removed" || len(r.eng.calls())+len(r.engV.calls()) != 0 {
		t.Fatalf("pending %+v restarts %d", p, len(r.eng.calls())+len(r.engV.calls()))
	}
	if err := r.m.Save(Change{Order: []string{"v1", "nope"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v, want ErrNotFound", err)
	}
}

// A label edit applies at once, so nothing is ever pending; a reader that
// runs while the save swaps saved and running must never see it half done.
func TestViewNeverSeesAHalfDoneSave(t *testing.T) {
	r := newRig(t, twoCams, testOpts)
	stop := make(chan struct{})
	bad := make(chan Pending, 1)
	go func() {
		for {
			select {
			case <-stop:
				close(bad)
				return
			default:
			}
			if _, _, _, p := r.m.View(); p.Count != 0 {
				bad <- p
				close(bad)
				<-stop
				return
			}
		}
	}()
	for i := range 200 {
		c := r.cam("tc")
		c.Label = "Label " + string(rune('a'+i%26))
		if err := r.m.Save(Change{Upsert: &c, OldID: "tc"}); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	if p, ok := <-bad; ok {
		t.Fatalf("a reader saw a pending change during a label edit: %+v", p)
	}
}
