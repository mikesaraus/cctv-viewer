package server

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type pendingResp struct {
	Cameras []struct{ ID, Label string }
	Pending struct {
		Count   int               `json:"count"`
		Cameras map[string]string `json:"cameras"`
		Removed []struct {
			ID, Label, Type string
		} `json:"removed"`
	} `json:"pending"`
}

func decodePending(t *testing.T, body []byte) pendingResp {
	t.Helper()
	var p pendingResp
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return p
}

func runningHas(t *testing.T, f *fixture, id string) bool {
	t.Helper()
	return strings.Contains(f.send(t, opt{}, "GET", "/api/cameras", "").Body.String(), `"id":"`+id+`"`)
}

func TestSettingsAddIsPendingUntilApply(t *testing.T) {
	f := newFixture(t)
	before := f.eng.n
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/garage", newCam)
	if rec.Code != 200 {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	p := decodePending(t, rec.Body.Bytes())
	if p.Pending.Count != 1 || p.Pending.Cameras["garage"] != "new" {
		t.Fatalf("pending after add = %+v, want garage new", p.Pending)
	}
	found := false
	for _, c := range p.Cameras {
		found = found || c.ID == "garage"
	}
	if !found {
		t.Fatal("saved list does not show the new camera")
	}
	if runningHas(t, f, "garage") {
		t.Fatal("/api/cameras lists the camera before apply")
	}
	if f.eng.n != before {
		t.Fatalf("restarts after save = %d, want none", f.eng.n-before)
	}
	rec = f.send(t, opt{}, "POST", "/api/settings/apply", "{}")
	if rec.Code != 200 {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	if p = decodePending(t, rec.Body.Bytes()); p.Pending.Count != 0 {
		t.Fatalf("pending after apply = %+v", p.Pending)
	}
	if !runningHas(t, f, "garage") {
		t.Fatal("/api/cameras misses the camera after apply")
	}
	if f.eng.n != before+1 {
		t.Fatalf("restarts after apply = %d, want 1", f.eng.n-before)
	}
}

func TestSettingsUndoAfterDelete(t *testing.T) {
	f := newFixture(t)
	rec := f.send(t, opt{}, "DELETE", "/api/settings/cameras/tc70", "")
	if rec.Code != 200 {
		t.Fatalf("DELETE: %d %s", rec.Code, rec.Body)
	}
	p := decodePending(t, rec.Body.Bytes())
	if p.Pending.Cameras["tc70"] != "removed" || len(p.Pending.Removed) != 1 || p.Pending.Removed[0].ID != "tc70" ||
		p.Pending.Removed[0].Type != "tapo" || p.Pending.Removed[0].Label == "" {
		t.Fatalf("pending after delete = %+v", p.Pending)
	}
	if !runningHas(t, f, "tc70") {
		t.Fatal("tc70 stopped running before apply")
	}
	rec = f.send(t, opt{}, "POST", "/api/settings/undo", "{}")
	if rec.Code != 200 {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
	p = decodePending(t, rec.Body.Bytes())
	found := false
	for _, c := range p.Cameras {
		found = found || c.ID == "tc70"
	}
	if p.Pending.Count != 0 || !found {
		t.Fatalf("after undo: pending %+v, tc70 listed %v", p.Pending, found)
	}
	if !strings.Contains(rec.Body.String(), `"id":"tc70"`) || !strings.Contains(rec.Body.String(), `"login":{"set":true}`) {
		t.Fatalf("tc70 login not back after undo: %s", rec.Body)
	}
}

func TestSettingsApplyUndoGuards(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/api/settings/apply", "/api/settings/undo"} {
		if rec := f.send(t, opt{noCookie: true}, "POST", p, "{}"); rec.Code != 401 {
			t.Errorf("%s without session: %d, want 401", p, rec.Code)
		}
		if rec := f.send(t, opt{from: "192.168.20.5:1", xff: "192.168.0.5"}, "POST", p, "{}"); rec.Code != 403 {
			t.Errorf("%s from IoT: %d, want 403", p, rec.Code)
		}
	}
}

func TestSettingsApplyFailureKeepsPending(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "PUT", "/api/settings/cameras/garage", newCam)
	f.eng.fail(errors.New("boom"))
	rec := f.send(t, opt{}, "POST", "/api/settings/apply", "{}")
	if rec.Code != 500 || errBody(t, rec)["error"] != "apply_failed" {
		t.Fatalf("apply with failing engine: %d %s", rec.Code, rec.Body)
	}
	f.eng.fail(nil)
	p := decodePending(t, f.send(t, opt{}, "GET", "/api/settings/cameras", "").Body.Bytes())
	if p.Pending.Cameras["garage"] != "new" {
		t.Fatalf("pending after failed apply = %+v, want garage still new", p.Pending)
	}
	if runningHas(t, f, "garage") {
		t.Fatal("failed apply left the camera running")
	}
}

// Writes look cameras up in the saved list, not the running one.
func TestSettingsEditPendingNewCamera(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "PUT", "/api/settings/cameras/garage", newCam)
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/garage",
		`{"type":"tapo","address":"192.168.20.50","label":"Garage door","quality":"hd","login":{"user":"","password":""}}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"label":"Garage door"`) {
		t.Fatalf("edit a pending camera: %d %s", rec.Code, rec.Body)
	}
	if p := decodePending(t, rec.Body.Bytes()); p.Pending.Cameras["garage"] != "new" || !strings.Contains(rec.Body.String(), `"id":"garage","type":"tapo","address":"192.168.20.50","label":"Garage door","enabled":true,"quality":"hd","port":554,"probe":2020,"login":{"set":true}`) {
		t.Fatalf("after edit: %s", rec.Body)
	}
}

func TestSettingsEditKeepsPendingSwitchOff(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "POST", "/api/settings/cameras/tc70/enabled", `{"enabled":false}`)
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/tc70",
		`{"type":"tapo","address":"192.168.20.189","label":"Porch","quality":"sd","login":{"user":"","password":""}}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"label":"Porch","enabled":false`) {
		t.Fatalf("edit after a pending switch-off turned it on: %d %s", rec.Code, rec.Body)
	}
}

func TestSettingsReAddPendingRemoval(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "DELETE", "/api/settings/cameras/tc70", "")
	rec := f.send(t, opt{}, "PUT", "/api/settings/cameras/tc70",
		`{"create":true,"type":"tapo","address":"192.168.20.77","label":"New TC70","quality":"sd","login":{"user":"nu","password":"np-secret-2"}}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"label":"New TC70"`) {
		t.Fatalf("re-add the id of a pending removal: %d %s", rec.Code, rec.Body)
	}
}

func TestSettingsOrderWithPendingDelete(t *testing.T) {
	f := newFixture(t)
	f.send(t, opt{}, "DELETE", "/api/settings/cameras/tc70", "")
	if rec := f.send(t, opt{}, "POST", "/api/settings/order", `{"ids":["v380-152","tc70"]}`); rec.Code != 200 {
		t.Fatalf("grid order with a pending delete: %d %s", rec.Code, rec.Body)
	}
	if body := f.send(t, opt{}, "GET", "/api/cameras", "").Body.String(); strings.Index(body, `"id":"v380-152"`) > strings.Index(body, `"id":"tc70"`) {
		t.Fatalf("running order not changed: %s", body)
	}
}

func TestApplyPrunesADeletedCameraFromLayouts(t *testing.T) {
	f := newFixture(t)
	if _, err := f.groups.Create("Front", []string{"tc70", "v380-152"}, 4, func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if rec := f.send(t, opt{}, "DELETE", "/api/settings/cameras/tc70", ""); rec.Code != 200 {
		t.Fatalf("DELETE: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(f.groups.Get().Groups[0].Cameras, ","); got != "tc70,v380-152" {
		t.Fatalf("pruned before apply (Undo could still bring it back): %q", got)
	}
	if rec := f.send(t, opt{}, "POST", "/api/settings/apply", "{}"); rec.Code != 200 {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(f.groups.Get().Groups[0].Cameras, ","); got != "v380-152" {
		t.Fatalf("layout cameras after apply = %q, want v380-152", got)
	}
	if got := f.logs.all(); !strings.Contains(got, "layouts: dropped removed cameras: Front: tc70") {
		t.Fatalf("log %q", got)
	}
}
