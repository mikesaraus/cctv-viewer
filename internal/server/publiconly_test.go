package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

var publicOnlyStatic = fstest.MapFS{
	"index.html":           {Data: []byte("<!doctype html>")},
	"assets/app.js":        {Data: []byte("console.log(1)")},
	"icon.svg":             {Data: []byte("<svg/>")},
	"manifest.webmanifest": {Data: []byte("{}")},
}

// reached is a stand-in for the routes: it answers 200 "reached".
var reached = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_, _ = w.Write([]byte("reached"))
})

func serveFrom(h http.Handler, method, target, remote string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = remote
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestPublicOnlyWithoutNetworksLimitsNobody(t *testing.T) {
	h := publicOnly(nil, publicOnlyStatic, reached)
	for _, p := range []string{"/", "/api/cameras", "/api/settings/cameras"} {
		if rec := serveFrom(h, "GET", p, "198.51.100.7:1"); rec.Body.String() != "reached" {
			t.Errorf("GET %s: %d %q, want it reached", p, rec.Code, rec.Body)
		}
	}
}

func TestPublicOnly(t *testing.T) {
	h := publicOnly(mustPrefixes(t, "192.168.0.0/24"), publicOnlyStatic, reached)
	const outside = "198.51.100.7:4321"

	// What a visitor outside the networks may still open.
	for _, c := range []struct{ method, path string }{
		{"GET", "/public"}, {"GET", "/public/"}, {"HEAD", "/public"},
		{"GET", "/api/public"}, {"GET", "/api/public?viewer=abc"}, {"HEAD", "/api/public"},
		{"GET", "/api/public/ws?src=cam1&viewer=abc"},
		{"GET", "/assets/app.js"}, {"GET", "/icon.svg"}, {"GET", "/manifest.webmanifest"},
	} {
		if rec := serveFrom(h, c.method, c.path, outside); rec.Body.String() != "reached" {
			t.Errorf("outside %s %s: %d %q, want it reached", c.method, c.path, rec.Code, rec.Body)
		}
	}

	// Other pages go to the public view.
	for _, p := range []string{"/", "/index.html", "/minimal", "/cam/tc70", "/assets", "/assets/gone.js",
		"/assets/../index.html", "/public%2F"} {
		rec := serveFrom(h, "GET", p, outside)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/public" {
			t.Errorf("outside GET %s: %d Location %q, want 302 to /public", p, rec.Code, rec.Header().Get("Location"))
		}
	}

	// Everything else is refused, whatever the method or spelling.
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/cameras"}, {"GET", "/api/setup"}, {"POST", "/api/setup"}, {"POST", "/api/login"},
		{"GET", "/api/ws?src=cam1"}, {"GET", "/api/public/viewers"}, {"GET", "/api/groups"},
		{"GET", "/api/settings/cameras"}, {"PUT", "/api/settings/site"}, {"GET", "/api"},
		{"GET", "/api/nope"}, {"POST", "/public"}, {"DELETE", "/assets/app.js"},
		{"GET", "/public/../api/cameras"}, {"GET", "/api/public/../cameras"},
		{"GET", "/api%2Fcameras"}, {"GET", "/api/public%2Fws"},
	} {
		rec := serveFrom(h, c.method, c.path, outside)
		var body struct{ Error string }
		if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Error != "public_only" {
			t.Errorf("outside %s %s: %d %q, want 403 public_only", c.method, c.path, rec.Code, rec.Body)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("outside %s %s: Cache-Control %q, want no-store", c.method, c.path, rec.Header().Get("Cache-Control"))
		}
	}

	// Inside the networks, and on this machine, nothing is limited.
	for _, remote := range []string{"192.168.0.7:1", "[::ffff:192.168.0.7]:1", "127.0.0.1:1", "[::1]:1"} {
		for _, p := range []string{"/", "/api/cameras", "/api/settings/cameras", "/minimal"} {
			if rec := serveFrom(h, "GET", p, remote); rec.Body.String() != "reached" {
				t.Errorf("%s GET %s: %d %q, want it reached", remote, p, rec.Code, rec.Body)
			}
		}
	}

	// X-Forwarded-For is not believed.
	r := httptest.NewRequest("GET", "/api/cameras", nil)
	r.RemoteAddr = outside
	r.Header.Set("X-Forwarded-For", "192.168.0.7")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("X-Forwarded-For from inside: %d, want 403", rec.Code)
	}
}

// The real routes: a session doesn't lift the limit, and the public view
// still works.
func TestFullFromLimitsTheGateway(t *testing.T) {
	f := newFixture(t, func(d *Deps) { d.FullFrom = mustPrefixes(t, "192.168.0.0/24") })
	do := func(method, path, remote string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(""))
		r.RemoteAddr = remote
		if c != nil {
			r.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, r)
		return rec
	}
	const outside, inside = "198.51.100.7:1", "192.168.0.7:1"

	if rec := do("GET", "/api/cameras", outside, f.cookie); rec.Code != http.StatusForbidden {
		t.Errorf("outside with a session, /api/cameras: %d, want 403", rec.Code)
	}
	if rec := do("GET", "/api/cameras", inside, f.cookie); rec.Code != http.StatusOK {
		t.Errorf("inside with a session, /api/cameras: %d %s, want 200", rec.Code, rec.Body)
	}
	// The fixture has no public layout, so the handler itself answers 404
	// no_public_view: what matters is that it was reached.
	if rec := do("GET", "/api/public", outside, nil); rec.Code == http.StatusForbidden || strings.Contains(rec.Body.String(), "public_only") {
		t.Errorf("outside /api/public: %d %s, want the public handler to answer", rec.Code, rec.Body)
	}
	if rec := do("GET", "/public", outside, nil); rec.Code != http.StatusOK || rec.Body.String() == "" {
		t.Errorf("outside /public: %d %q, want the page", rec.Code, rec.Body)
	}
	if rec := do("GET", "/", outside, nil); rec.Code != http.StatusFound {
		t.Errorf("outside /: %d, want 302", rec.Code)
	}
	if rec := do("POST", "/api/login", outside, nil); rec.Code != http.StatusForbidden {
		t.Errorf("outside POST /api/login: %d, want 403", rec.Code)
	}
	// Refusals still name the page build, so an open page can reload itself.
	if rec := do("GET", "/api/cameras", outside, nil); rec.Header().Get("X-Cctv-Build") == "" {
		t.Error("403 from /api/ carries no X-Cctv-Build header")
	}
}
