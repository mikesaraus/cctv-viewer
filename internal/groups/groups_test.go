package groups

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func known(ids ...string) func(string) bool {
	m := map[string]bool{}
	for _, id := range ids {
		m[id] = true
	}
	return func(id string) bool { return m[id] }
}

var all = known("a", "b", "c")

func open(t *testing.T) (*Store, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "layouts.json")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

func field(t *testing.T, err error) string {
	t.Helper()
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("want a FieldError, got %v", err)
	}
	return fe.Field
}

func TestOpenMissingFileIsEmpty(t *testing.T) {
	s, _ := open(t)
	d := s.Get()
	if len(d.Groups) != 0 || d.Public != "" || d.PublicMax != 10 || s.Warn != nil {
		t.Fatalf("got %+v warn %v", d, s.Warn)
	}
}

func TestOpenBadFileWarnsAndStartsEmpty(t *testing.T) {
	p := filepath.Join(t.TempDir(), "layouts.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.Warn == nil || len(s.Get().Groups) != 0 || s.Get().PublicMax != 10 {
		t.Fatalf("warn %v data %+v", s.Warn, s.Get())
	}
}

func TestCreateMakesSlugIDsAndKeepsThemOnRename(t *testing.T) {
	s, _ := open(t)
	d, err := s.Create("Store Front", []string{"b", "a"}, 4, all)
	if err != nil {
		t.Fatal(err)
	}
	if g := d.Groups[0]; g.ID != "store-front" || g.Name != "Store Front" || strings.Join(g.Cameras, ",") != "b,a" || g.Layout != 4 {
		t.Fatalf("got %+v", g)
	}
	if _, err := s.Create("store front", nil, All, all); field(t, err) != "name" {
		t.Fatal("same name ignoring case must clash")
	}
	d, err = s.Create("Store-front!", nil, All, all)
	if err != nil {
		t.Fatal(err)
	}
	if d.Groups[1].ID != "store-front-2" {
		t.Fatalf("second id %q", d.Groups[1].ID)
	}
	d, err = s.Update("store-front", "Shop", []string{"c"}, 9, all)
	if err != nil {
		t.Fatal(err)
	}
	if g := d.Groups[0]; g.ID != "store-front" || g.Name != "Shop" || g.Layout != 9 || g.Cameras[0] != "c" {
		t.Fatalf("after rename %+v", g)
	}
	if _, err := s.Create("   ", nil, All, all); field(t, err) != "name" {
		t.Fatal("blank name")
	}
	d, err = s.Create("Ñ", nil, All, all) // nothing left to slug
	if err != nil {
		t.Fatal(err)
	}
	if d.Groups[2].ID != "layout" {
		t.Fatalf("fallback id %q", d.Groups[2].ID)
	}
}

func TestValidation(t *testing.T) {
	s, _ := open(t)
	cases := []struct {
		name   string
		cams   []string
		layout Layout
		field  string
	}{
		{strings.Repeat("x", 41), nil, All, "name"},
		{"ok", []string{"a", "a"}, All, "cameras"},
		{"ok", []string{"zz"}, All, "cameras"},
		{"ok", nil, 2, "layout"},
	}
	for _, c := range cases {
		if _, err := s.Create(c.name, c.cams, c.layout, all); field(t, err) != c.field {
			t.Errorf("%+v: wrong field", c)
		}
	}
	if _, err := s.Update("nope", "x", nil, All, all); !errors.Is(err, ErrNotFound) {
		t.Errorf("update unknown: %v", err)
	}
	if _, err := s.Delete("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete unknown: %v", err)
	}
}

func TestLayoutJSON(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Layout
		ok   bool
	}{{`"all"`, All, true}, {`1`, 1, true}, {`16`, 16, true}, {`2`, 0, false}, {`"x"`, 0, false}} {
		var l Layout
		err := json.Unmarshal([]byte(c.in), &l)
		if (err == nil) != c.ok || (c.ok && l != c.want) {
			t.Errorf("%s: got %v %v", c.in, l, err)
		}
	}
	b, _ := json.Marshal([]Layout{All, 4})
	if string(b) != `["all",4]` {
		t.Errorf("marshal %s", b)
	}
}

func TestDeletePublicClearsPublic(t *testing.T) {
	s, _ := open(t)
	s.Create("Front", nil, All, all)
	if _, err := s.SetPublic("front", 0); err != nil {
		t.Fatal(err)
	}
	d, err := s.Delete("front")
	if err != nil {
		t.Fatal(err)
	}
	if d.Public != "" || len(d.Groups) != 0 {
		t.Fatalf("got %+v", d)
	}
}

func TestSetPublicRejectsUnknownAndMaxOutOfRange(t *testing.T) {
	s, _ := open(t)
	s.Create("Front", nil, All, all)
	if _, err := s.SetPublic("nope", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := s.SetPublic("front", 51); field(t, err) != "publicMax" {
		t.Fatal("51")
	}
	d, err := s.SetPublic("front", 0)
	if err != nil || d.Public != "front" || d.PublicMax != 10 {
		t.Fatalf("got %+v %v", d, err)
	}
	d, err = s.SetPublic("front", 25)
	if err != nil || d.PublicMax != 25 {
		t.Fatalf("max: %+v %v", d, err)
	}
	d, err = s.SetPublic("", 0)
	if err != nil || d.Public != "" || d.PublicMax != 25 {
		t.Fatalf("off: %+v %v", d, err)
	}
}

func TestWritesMode600AndReloads(t *testing.T) {
	s, p := open(t)
	s.Create("Front", []string{"a", "b"}, 4, all)
	s.SetPublic("front", 12)
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	s2, err := Open(p)
	if err != nil || s2.Warn != nil {
		t.Fatal(err, s2.Warn)
	}
	a, _ := json.Marshal(s.Get())
	b, _ := json.Marshal(s2.Get())
	if string(a) != string(b) {
		t.Fatalf("reload\n%s\n%s", a, b)
	}
}

func TestGetIsACopy(t *testing.T) {
	s, _ := open(t)
	s.Create("Front", []string{"a"}, 4, all)
	d := s.Get()
	d.Groups[0].Cameras[0] = "changed"
	if s.Get().Groups[0].Cameras[0] != "a" {
		t.Fatal("Get shares memory with the store")
	}
}

func TestVisibleSkipsUnknownAndInactive(t *testing.T) {
	g := Group{Cameras: []string{"c", "gone", "a", "off"}}
	active := known("a", "c")
	if got := strings.Join(Visible(g, active), ","); got != "c,a" {
		t.Fatalf("got %s", got)
	}
}

func TestPublicGroup(t *testing.T) {
	s, _ := open(t)
	s.Create("Front", []string{"a"}, 4, all)
	if _, ok := s.Get().PublicGroup(); ok {
		t.Fatal("none public yet")
	}
	s.SetPublic("front", 0)
	g, ok := s.Get().PublicGroup()
	if !ok || g.ID != "front" {
		t.Fatalf("got %+v %v", g, ok)
	}
}

func TestUpdateRejectsCamerasThatAreGone(t *testing.T) {
	s, _ := open(t)
	s.Create("Front", []string{"a", "b"}, 4, all)
	// b was removed from cameras.conf; the server lists groups without it, so a page sending it is wrong
	d, err := s.Update("front", "Front", []string{"b", "a"}, 4, known("a"))
	if err == nil {
		t.Fatalf("an unknown camera on write is an error, got %+v", d)
	}
}

func TestSetMaxKeepsPublic(t *testing.T) {
	s, _ := open(t)
	s.Create("Front", nil, All, all)
	s.SetPublic("front", 0)
	d, err := s.SetMax(30)
	if err != nil || d.Public != "front" || d.PublicMax != 30 {
		t.Fatalf("got %+v %v", d, err)
	}
	for _, bad := range []int{0, 51} {
		if _, err := s.SetMax(bad); field(t, err) != "publicMax" {
			t.Fatalf("%d: %v", bad, err)
		}
	}
}

func TestPruneDropsGoneCamerasAndWritesOnlyOnChange(t *testing.T) {
	s, p := open(t)
	s.Create("Front", []string{"a", "b", "c"}, 4, all)
	s.Create("Back", []string{"c"}, 1, all)
	s.SetPublic("back", 10)

	before, _ := os.Stat(p)
	if dropped, err := s.Prune(all); err != nil || len(dropped) != 0 {
		t.Fatal(dropped, err)
	}
	if after, _ := os.Stat(p); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("nothing to prune, but the file was written")
	}

	dropped, err := s.Prune(known("a")) // b and c are gone
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(dropped); got != "[Front: b, c Back: c]" {
		t.Fatalf("dropped %s", got)
	}
	d := s.Get()
	if got := strings.Join(d.Groups[0].Cameras, ","); got != "a" {
		t.Fatalf("Front cameras %q", got)
	}
	if len(d.Groups[1].Cameras) != 0 || d.Public != "back" {
		t.Fatalf("Back %+v public %q: an emptied layout stays (and stays public)", d.Groups[1], d.Public)
	}
	s2, _ := Open(p)
	if got := strings.Join(s2.Get().Groups[0].Cameras, ","); got != "a" {
		t.Fatalf("not written: %q", got)
	}
}

func TestVersionChangesOnEveryWriteOnly(t *testing.T) {
	s, _ := open(t)
	v0 := s.Version()
	s.Get()
	s.Prune(all) // nothing to prune
	if s.Version() != v0 {
		t.Fatal("version moved without a write")
	}
	s.Create("Front", []string{"a"}, 4, all)
	v1 := s.Version()
	s.SetPublic("front", 10)
	if v1 == v0 || s.Version() == v1 {
		t.Fatalf("versions %d %d %d", v0, v1, s.Version())
	}
}

func TestReorderSetsTheOrderAndSaves(t *testing.T) {
	p := filepath.Join(t.TempDir(), "layouts.json")
	s, _ := Open(p)
	for _, n := range []string{"Front", "Back", "Side"} {
		if _, err := s.Create(n, []string{"a"}, All, all); err != nil {
			t.Fatal(err)
		}
	}
	v := s.Version()
	d, err := s.Reorder([]string{"side", "front", "back"})
	if err != nil {
		t.Fatal(err)
	}
	names := func(gs []Group) (out []string) {
		for _, g := range gs {
			out = append(out, g.Name)
		}
		return
	}
	if got := strings.Join(names(d.Groups), ","); got != "Side,Front,Back" {
		t.Fatalf("order = %s", got)
	}
	if s.Version() == v {
		t.Error("version did not change")
	}
	r, _ := Open(p)
	if got := strings.Join(names(r.Get().Groups), ","); got != "Side,Front,Back" {
		t.Fatalf("reloaded order = %s", got)
	}
}

func TestReorderRefusesAStaleList(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "layouts.json"))
	for _, n := range []string{"Front", "Back"} {
		if _, err := s.Create(n, []string{"a"}, All, all); err != nil {
			t.Fatal(err)
		}
	}
	for _, ids := range [][]string{
		{"front"},                 // one missing (made elsewhere meanwhile)
		{"back", "front", "side"}, // one unknown (deleted elsewhere)
		{"back", "back"},          // twice
		{},
	} {
		if _, err := s.Reorder(ids); !errors.Is(err, ErrStale) {
			t.Errorf("Reorder(%v) = %v, want ErrStale", ids, err)
		}
	}
	if got := s.Get().Groups[0].ID; got != "front" {
		t.Errorf("order changed: first is %s", got)
	}
}
