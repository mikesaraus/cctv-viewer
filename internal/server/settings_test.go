package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cctv-viewer/internal/auth"
)

type opt struct {
	from, ct, xff string
	noCookie      bool
}

// send is do with a chosen peer address and Content-Type (default JSON).
func (f *fixture) send(t *testing.T, o opt, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:5555"
	if o.from != "" {
		req.RemoteAddr = o.from
	}
	ct := "application/json"
	if o.ct != "" {
		ct = o.ct
	}
	if body != "" || method != "GET" {
		req.Header.Set("Content-Type", ct)
	}
	if o.xff != "" {
		req.Header.Set("X-Forwarded-For", o.xff)
	}
	if !o.noCookie {
		req.AddCookie(f.cookie)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func newSetupAuth() (*auth.Auth, error) {
	return auth.New("", []byte(strings.Repeat("k", 32)), func(string, []byte) error { return nil }, nil)
}

func errBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	m := map[string]string{}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return m
}

const newCam = `{"type":"tapo","address":"192.168.20.50","label":"Garage","quality":"hd","login":{"user":"gu","password":"gp-secret-1"}}`

func TestSettingsWritesNeedHomeNetwork(t *testing.T) {
	f := newFixture(t)
	iot := opt{from: "192.168.20.5:1", xff: "192.168.0.5"}
	for _, c := range []struct{ m, p, b string }{
		{"PUT", "/api/settings/cameras/garage", newCam},
		{"DELETE", "/api/settings/cameras/tc70", ""},
		{"POST", "/api/settings/cameras/tc70/enabled", `{"enabled":false}`},
		{"POST", "/api/settings/order", `{"ids":["v380-152","tc70"]}`},
		{"POST", "/api/settings/password", `{"current":"x","new":"yyyyyyyyyy"}`},
		{"POST", "/api/setup", `{"password":"yyyyyyyyyy"}`},
	} {
		o := iot
		if c.p == "/api/setup" {
			o.noCookie = true
		}
		rec := f.send(t, o, c.m, c.p, c.b)
		if rec.Code != 403 || errBody(t, rec)["error"] != "settings_not_allowed_here" {
			t.Errorf("%s %s from IoT: %d %s, want 403 settings_not_allowed_here", c.m, c.p, rec.Code, rec.Body)
		}
	}
	for _, from := range []string{"127.0.0.1:1", "[::1]:1", "[::ffff:127.0.0.1]:1", "192.168.0.7:1", "[::ffff:192.168.0.7]:1"} {
		rec := f.send(t, opt{from: from}, "PUT", "/api/settings/cameras/garage", newCam)
		if rec.Code != 200 {
			t.Errorf("PUT from %s: %d %s", from, rec.Code, rec.Body)
		}
		f.send(t, opt{from: from}, "DELETE", "/api/settings/cameras/garage", "")
	}
	rec := f.send(t, iot, "GET", "/api/settings/cameras", "")
	var got struct{ CanEdit bool }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.CanEdit {
		t.Errorf("GET from IoT: %d %s, want 200 canEdit false", rec.Code, rec.Body)
	}
	rec = f.send(t, opt{from: "192.168.0.7:1"}, "GET", "/api/settings/cameras", "")
	if json.Unmarshal(rec.Body.Bytes(), &got) != nil || !got.CanEdit {
		t.Errorf("GET from home: %s, want canEdit true", rec.Body)
	}
}

func TestSettingsRequireSession(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct{ m, p string }{
		{"GET", "/api/settings/cameras"}, {"PUT", "/api/settings/cameras/x"},
		{"DELETE", "/api/settings/cameras/x"}, {"POST", "/api/settings/cameras/x/enabled"},
		{"POST", "/api/settings/order"}, {"POST", "/api/settings/password"},
	} {
		if rec := f.send(t, opt{noCookie: true, from: "192.168.20.5:1"}, c.m, c.p, "{}"); rec.Code != 401 {
			t.Errorf("%s %s without session: %d, want 401", c.m, c.p, rec.Code)
		}
	}
}

func TestSettingsList(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "GET", "/api/settings/cameras", "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got struct {
		CanEdit, Comments, Decoder bool
		Cameras                    []map[string]any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.CanEdit || !got.Decoder || got.Comments || len(got.Cameras) != 2 {
		t.Fatalf("%+v", got)
	}
	tc, v := got.Cameras[0], got.Cameras[1]
	if tc["id"] != "tc70" || tc["quality"] == nil || tc["device"] != nil || tc["lens"] != nil || tc["port"] == nil || tc["probe"] == nil || tc["enabled"] != true {
		t.Errorf("tc70 = %v", tc)
	}
	if v["device"] != "12345678" || v["lens"] != "both" || v["quality"] != nil {
		t.Errorf("v380 = %v", v)
	}
	if l, _ := tc["login"].(map[string]any); l["set"] != true || len(l) != 1 {
		t.Errorf("login = %v", tc["login"])
	}
}

func TestSettingsNeverReturnsSecrets(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/garage", newCam)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	bodies := []string{rec.Body.String(), f.send(t, opt{}, "GET", "/api/settings/cameras", "").Body.String(),
		f.send(t, opt{}, "GET", "/api/cameras", "").Body.String()}
	for _, v := range f.live.Secrets() {
		for _, b := range bodies {
			if strings.Contains(b, v) {
				t.Errorf("a response carries a stored secret value: %s", b)
			}
		}
	}
	for _, v := range []string{"gp-secret-1", tcUser, tcPass, v3Pass} {
		for _, b := range bodies {
			if strings.Contains(b, v) {
				t.Errorf("response carries %q", v)
			}
		}
	}
}

func TestSettingsWriteNeedsJSON(t *testing.T) {
	f := newFixture(t)
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded"} {
		rec := f.send(t, opt{ct: ct}, "PUT", "/api/settings/cameras/garage", newCam)
		if rec.Code != 415 || errBody(t, rec)["error"] != "unsupported_media_type" {
			t.Errorf("%s: %d %s", ct, rec.Code, rec.Body)
		}
	}
	if rec := f.send(t, opt{ct: "application/json; charset=utf-8"}, "PUT", "/api/settings/cameras/garage", newCam); rec.Code != 200 {
		t.Errorf("charset param: %d %s", rec.Code, rec.Body)
	}
	if rec := f.send(t, opt{ct: "text/plain"}, "POST", "/api/settings/password", `{}`); rec.Code != 415 {
		t.Errorf("password: %d", rec.Code)
	}
	if rec := f.send(t, opt{ct: "text/plain", noCookie: true}, "POST", "/api/setup", `{}`); rec.Code != 415 {
		t.Errorf("setup: %d", rec.Code)
	}
}

func TestSettingsFieldError(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/garage",
		`{"type":"tapo","address":"nope","label":"G","login":{"user":"u","password":"p"}}`)
	m := errBody(t, rec)
	if rec.Code != 400 || m["error"] != "invalid" || m["field"] != "address" || m["message"] == "" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	// Type cannot change on an existing id (R-T4c).
	rec = f.send(t, opt{}, "PUT", "/api/settings/cameras/tc70", `{"type":"v380","address":"192.168.20.189","label":"x","device":"1"}`)
	m = errBody(t, rec)
	if rec.Code != 400 || m["field"] != "type" || m["message"] != "type can't be changed" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"type":"tapo","bogus":1}`, `not json`, `{"type":"tapo","label":"` + strings.Repeat("a", 9000) + `"}`} {
		rec = f.send(t, opt{}, "PUT", "/api/settings/cameras/garage", body)
		if rec.Code != 400 || errBody(t, rec)["error"] != "bad_request" {
			t.Errorf("%.30s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestSettingsApplyFailed(t *testing.T) {
	f := newFixture(t)
	f.eng.fail(errors.New("boom"))
	if rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/garage", newCam); rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	rec := f.send(t, opt{}, "POST", "/api/settings/apply", "{}")
	if rec.Code != 500 || errBody(t, rec)["error"] != "apply_failed" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestSettingsEditRenameDeleteEnable(t *testing.T) {
	f := newFixture(t)
	// Rename tc70, keep its login (blank login fields keep).
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/tc70",
		`{"newId":"porch","type":"tapo","address":"192.168.20.189","label":"Porch","quality":"hd","login":{"user":"","password":""}}`)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	ids := ""
	for _, c := range decodePending(t, rec.Body.Bytes()).Cameras {
		ids += c.ID + ","
	}
	if ids != "porch,v380-152," {
		t.Errorf("saved list %q: %s", ids, rec.Body)
	}
	if rec = f.send(t, opt{}, "POST", "/api/settings/cameras/porch/enabled", `{"enabled":false}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Errorf("disable: %d %s", rec.Code, rec.Body)
	}
	if rec = f.send(t, opt{}, "POST", "/api/settings/cameras/nope/enabled", `{"enabled":false}`); rec.Code != 404 {
		t.Errorf("enabled unknown: %d", rec.Code)
	}
	if rec = f.send(t, opt{}, "DELETE", "/api/settings/cameras/nope", ""); rec.Code != 404 || errBody(t, rec)["error"] != "not_found" {
		t.Errorf("delete unknown: %d %s", rec.Code, rec.Body)
	}
	if rec = f.send(t, opt{}, "DELETE", "/api/settings/cameras/porch", ""); rec.Code != 200 {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
}

func TestCamerasListsActiveOnlyWithLens(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "POST", "/api/settings/cameras/tc70/enabled", `{"enabled":false}`)
	f.send(t, opt{}, "POST", "/api/settings/apply", "{}")
	var cams []map[string]any
	if err := json.Unmarshal(f.do(t, "GET", "/api/cameras", "", f.cookie).Body.Bytes(), &cams); err != nil {
		t.Fatal(err)
	}
	if len(cams) != 1 || cams[0]["id"] != "v380-152" || cams[0]["lens"] != "both" {
		t.Fatalf("%v", cams)
	}
	f.send(t, opt{}, "POST", "/api/settings/cameras/tc70/enabled", `{"enabled":true}`)
	f.send(t, opt{}, "POST", "/api/settings/apply", "{}")
	cams = nil
	json.Unmarshal(f.do(t, "GET", "/api/cameras", "", f.cookie).Body.Bytes(), &cams)
	if len(cams) != 2 {
		t.Fatalf("%v", cams)
	}
	if _, has := cams[0]["lens"]; has {
		t.Errorf("tapo has lens: %v", cams[0])
	}
}

func TestSetupRoutes(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{noCookie: true, from: "192.168.20.5:1"}, "GET", "/api/setup", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"needed":false}` {
		t.Errorf("GET: %d %s", rec.Code, rec.Body)
	}
	rec = f.send(t, opt{noCookie: true, from: "192.168.0.7:1"}, "POST", "/api/setup", `{"password":"another-pass-1"}`)
	if rec.Code != 409 {
		t.Errorf("POST when set: %d %s, want 409", rec.Code, rec.Body)
	}
	// A fresh gateway with no password: needed, then POST from home sets it.
	a2, err := newSetupAuth()
	if err != nil {
		t.Fatal(err)
	}
	f.auth = a2
	h := New(Deps{Live: f.live, SettingsFrom: mustPrefixes(t, "192.168.0.0/24"), Auth: a2, WS: http.NotFoundHandler(), Static: nil})
	do := func(from, method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/setup", strings.NewReader(body))
		req.RemoteAddr = from
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if r := do("192.168.20.5:1", "GET", ""); strings.TrimSpace(r.Body.String()) != `{"needed":true}` {
		t.Errorf("GET: %s", r.Body)
	}
	if r := do("192.168.20.5:1", "POST", `{"password":"another-pass-1"}`); r.Code != 403 {
		t.Errorf("POST from IoT: %d", r.Code)
	}
	if r := do("192.168.0.7:1", "POST", `{"password":"another-pass-1"}`); r.Code != 204 {
		t.Errorf("POST from home: %d %s", r.Code, r.Body)
	}
	if a2.SetupNeeded() {
		t.Error("setup still needed")
	}
}

func TestParsePrefixes(t *testing.T) {
	p, err := ParsePrefixes("192.168.0.0/24, 10.0.0.0/8")
	if err != nil || len(p) != 2 {
		t.Fatalf("%v %v", p, err)
	}
	for _, bad := range []string{"", "nope", "192.168.0.0/33"} {
		if _, err := ParsePrefixes(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}

func TestSettingsCreateOnExistingIDRefused(t *testing.T) {
	f := newFixture(t)
	before := f.send(t, opt{}, "GET", "/api/settings/cameras", "")
	for _, body := range []string{
		`{"create":true,"type":"tapo","address":"192.168.20.99","label":"Other","quality":"hd","login":{"user":"x","password":"y-secret-9"}}`,
		`{"create":true,"type":"v380","address":"192.168.20.99","label":"Other","device":"1","login":{"password":"y-secret-9"}}`,
	} {
		rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/tc70", body)
		m := errBody(t, rec)
		if rec.Code != 400 || m["error"] != "invalid" || m["field"] != "id" || m["message"] != "Another camera already has this id." {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	}
	after := f.send(t, opt{}, "GET", "/api/settings/cameras", "")
	if before.Body.String() != after.Body.String() {
		t.Errorf("list changed:\n%s\n%s", before.Body, after.Body)
	}
	// create on a new id works.
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/garage", `{"create":true,`+newCam[1:])
	if rec.Code != 200 {
		t.Errorf("create new: %d %s", rec.Code, rec.Body)
	}
}

func TestSettingsOrder(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "POST", "/api/settings/order", `{"ids":["v380-152","tc70"]}`)
	var got struct{ Cameras []struct{ ID string } }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Cameras) != 2 || got.Cameras[0].ID != "v380-152" {
		t.Fatalf("reorder: %d %s", rec.Code, rec.Body)
	}
	if rec := f.send(t, opt{}, "GET", "/api/cameras", ""); !strings.Contains(rec.Body.String(), `[{"id":"v380-152"`) {
		t.Errorf("/api/cameras not in the new order: %s", rec.Body)
	}
	f.eng.mu.Lock()
	n := f.eng.n
	f.eng.mu.Unlock()
	if n != 0 {
		t.Errorf("go2rtc restarted %d times for a reorder", n)
	}
	for body, code := range map[string]int{`{"ids":["tc70","nope"]}`: 404, `{"ids":[]}`: 400, `{}`: 400, `{"ids":["tc70","tc70"]}`: 400} {
		if rec := f.send(t, opt{}, "POST", "/api/settings/order", body); rec.Code != code {
			t.Errorf("%s: %d, want %d", body, rec.Code, code)
		}
	}
}
