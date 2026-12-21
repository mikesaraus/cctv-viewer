package server

import (
	"encoding/json"
	"strings"
	"testing"
)

type groupList struct {
	Groups []struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Cameras []string `json:"cameras"`
		Layout  any      `json:"layout"`
	} `json:"groups"`
	Public    string `json:"public"`
	PublicMax int    `json:"publicMax"`
	CanEdit   bool   `json:"canEdit"`
}

func decodeGroups(t *testing.T, body []byte) groupList {
	t.Helper()
	var g groupList
	if err := json.Unmarshal(body, &g); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return g
}

func TestGroupsCRUD(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "GET", "/api/groups", "")
	if g := decodeGroups(t, rec.Body.Bytes()); rec.Code != 200 || len(g.Groups) != 0 || g.PublicMax != 10 || !g.CanEdit {
		t.Fatalf("empty list: %d %s", rec.Code, rec.Body)
	}
	rec = f.send(t, opt{}, "POST", "/api/groups", `{"name":"Store","cameras":["v380-152","tc70"],"layout":4}`)
	g := decodeGroups(t, rec.Body.Bytes())
	if rec.Code != 200 || len(g.Groups) != 1 || g.Groups[0].ID != "store" || strings.Join(g.Groups[0].Cameras, ",") != "v380-152,tc70" || g.Groups[0].Layout != float64(4) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	rec = f.send(t, opt{}, "PUT", "/api/groups/store", `{"name":"Shop","cameras":["tc70"],"layout":"all"}`)
	if g := decodeGroups(t, rec.Body.Bytes()); rec.Code != 200 || g.Groups[0].Name != "Shop" || g.Groups[0].Layout != "all" {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	rec = f.send(t, opt{}, "POST", "/api/groups/public", `{"id":"store","publicMax":5}`)
	if g := decodeGroups(t, rec.Body.Bytes()); rec.Code != 200 || g.Public != "store" || g.PublicMax != 5 {
		t.Fatalf("public: %d %s", rec.Code, rec.Body)
	}
	rec = f.send(t, opt{}, "DELETE", "/api/groups/store", "")
	if g := decodeGroups(t, rec.Body.Bytes()); rec.Code != 200 || len(g.Groups) != 0 || g.Public != "" {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ m, p, b string }{
		{"PUT", "/api/groups/store", `{"name":"x","cameras":[],"layout":1}`},
		{"DELETE", "/api/groups/store", ""},
		{"POST", "/api/groups/public", `{"id":"store"}`},
	} {
		if rec := f.send(t, opt{}, c.m, c.p, c.b); rec.Code != 404 {
			t.Errorf("%s %s: %d", c.m, c.p, rec.Code)
		}
	}
}

func TestGroupsNeedSessionAndHomeNetwork(t *testing.T) {
	f := newFixture(t)
	if rec := f.send(t, opt{noCookie: true}, "GET", "/api/groups", ""); rec.Code != 401 {
		t.Errorf("list without session: %d", rec.Code)
	}
	if rec := f.send(t, opt{noCookie: true}, "POST", "/api/groups", `{"name":"x","cameras":[],"layout":1}`); rec.Code != 401 {
		t.Errorf("create without session: %d", rec.Code)
	}
	guest := opt{from: "10.0.32.5:1"}
	if rec := f.send(t, guest, "POST", "/api/groups", `{"name":"x","cameras":[],"layout":1}`); rec.Code != 403 {
		t.Errorf("create from another network: %d", rec.Code)
	}
	rec := f.send(t, guest, "GET", "/api/groups", "")
	if g := decodeGroups(t, rec.Body.Bytes()); rec.Code != 200 || g.CanEdit {
		t.Errorf("list from another network: %d %s", rec.Code, rec.Body)
	}
	if rec := f.send(t, opt{ct: "text/plain"}, "POST", "/api/groups", `{"name":"x","cameras":[],"layout":1}`); rec.Code != 415 {
		t.Errorf("not JSON: %d", rec.Code)
	}
}

func TestGroupsFieldErrors(t *testing.T) {
	f := newFixture(t)
	for body, field := range map[string]string{
		`{"name":"","cameras":[],"layout":1}`:               "name",
		`{"name":"x","cameras":["nope"],"layout":1}`:        "cameras",
		`{"name":"x","cameras":["tc70","tc70"],"layout":1}`: "cameras",
		`{"name":"x","cameras":[],"layout":3}`:              "layout",
	} {
		rec := f.send(t, opt{}, "POST", "/api/groups", body)
		if e := errBody(t, rec); rec.Code != 400 || e["field"] != field {
			t.Errorf("%s: %d %v", body, rec.Code, e)
		}
	}
	if rec := f.send(t, opt{}, "POST", "/api/groups/public", `{"id":"","publicMax":99}`); rec.Code != 400 || errBody(t, rec)["field"] != "publicMax" {
		t.Errorf("publicMax 99: %d %s", rec.Code, rec.Body)
	}
}

func TestGroupsListLeavesOutRemovedCameras(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "POST", "/api/groups", `{"name":"Store","cameras":["v380-152","tc70"],"layout":4}`)
	if rec := f.send(t, opt{}, "DELETE", "/api/settings/cameras/tc70", ""); rec.Code != 200 {
		t.Fatalf("remove camera: %d %s", rec.Code, rec.Body)
	}
	f.send(t, opt{}, "POST", "/api/settings/apply", "{}")
	g := decodeGroups(t, f.send(t, opt{}, "GET", "/api/groups", "").Body.Bytes())
	if strings.Join(g.Groups[0].Cameras, ",") != "v380-152" {
		t.Fatalf("got %+v", g.Groups[0])
	}
}

func TestGroupsNoRestart(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "POST", "/api/groups", `{"name":"Store","cameras":["tc70"],"layout":4}`)
	f.send(t, opt{}, "POST", "/api/groups/public", `{"id":"store"}`)
	f.eng.mu.Lock()
	n := f.eng.n
	f.eng.mu.Unlock()
	if n != 0 {
		t.Errorf("go2rtc restarted %d times", n)
	}
}

// A viewer-limit change sent without "id" leaves the public layout as it is:
// a page that is out of date must not switch a layout public again.
func TestGroupsPublicMaxAloneKeepsThePublicLayout(t *testing.T) {
	f := newFixture(t)
	if rec := f.send(t, opt{}, "POST", "/api/groups", `{"name":"Store","cameras":["tc70"],"layout":4}`); rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		body, public string
		max          float64
	}{
		{`{"publicMax":20}`, "", 20},      // nothing public: stays so
		{`{"id":"store"}`, "store", 20},   // switched on
		{`{"publicMax":30}`, "store", 30}, // still on
	} {
		rec := f.send(t, opt{}, "POST", "/api/groups/public", c.body)
		var v map[string]any
		json.Unmarshal(rec.Body.Bytes(), &v)
		if rec.Code != 200 || v["public"] != c.public || v["publicMax"] != c.max {
			t.Fatalf("%s: %d %s", c.body, rec.Code, rec.Body)
		}
	}
	if rec := f.send(t, opt{}, "POST", "/api/groups/public", `{}`); rec.Code != 400 {
		t.Fatalf("empty body: %d %s", rec.Code, rec.Body)
	}
}

func TestGroupsOrder(t *testing.T) {
	f := newFixture(t)
	for _, n := range []string{"Front", "Back"} {
		if rec := f.send(t, opt{}, "POST", "/api/groups", `{"name":"`+n+`","cameras":["tc70"],"layout":"all"}`); rec.Code != 200 {
			t.Fatalf("create %s: %d %s", n, rec.Code, rec.Body)
		}
	}
	rec := f.send(t, opt{}, "POST", "/api/groups/order", `{"ids":["back","front"]}`)
	g := decodeGroups(t, rec.Body.Bytes())
	if rec.Code != 200 || len(g.Groups) != 2 || g.Groups[0].ID != "back" || g.Groups[1].ID != "front" {
		t.Fatalf("order: %d %s", rec.Code, rec.Body)
	}
	if rec := f.send(t, opt{}, "POST", "/api/groups/order", `{"ids":["front"]}`); rec.Code != 409 || errBody(t, rec)["error"] != "conflict" {
		t.Errorf("stale list: %d %s", rec.Code, rec.Body)
	}
	if rec := f.send(t, opt{from: "192.168.20.5:1"}, "POST", "/api/groups/order", `{"ids":["front","back"]}`); rec.Code != 403 {
		t.Errorf("IoT network: %d", rec.Code)
	}
	if rec := f.send(t, opt{noCookie: true}, "POST", "/api/groups/order", `{"ids":["front","back"]}`); rec.Code != 401 {
		t.Errorf("no session: %d", rec.Code)
	}
	if got := f.groups.Get().Groups[0].ID; got != "back" {
		t.Errorf("first = %s after refused writes", got)
	}
}
