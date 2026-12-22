// Package server routes the gateway's HTTP API and serves the frontend.
package server

import (
	"cctv-viewer/internal/config"
	"cctv-viewer/internal/groups"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"net/http"
	"net/netip"
	"path"
	"regexp"
	"strings"
	"time"

	"cctv-viewer/internal/auth"
	"cctv-viewer/internal/hub"
	"cctv-viewer/internal/live"
	"cctv-viewer/internal/reach"
	"cctv-viewer/internal/site"
)

type Deps struct {
	Live         *live.Manager
	SettingsFrom []netip.Prefix // networks (besides loopback) that may write settings and run setup
	FullFrom     []netip.Prefix // networks (besides loopback) that get more than the public view; none = everyone
	Logf         func(string, ...any)
	Auth         *auth.Auth
	Hub          *hub.Hub
	Reach        *reach.Monitor
	WS           http.Handler  // stream WebSocket proxy (has no cookie check of its own)
	Static       fs.FS         // built frontend, index.html at its root
	Groups       *groups.Store // layout groups (layouts.json)
	PublicWS     PublicStreams // stream proxy for /api/public/ws (no login)
	Site         *site.Store   // site name (site.json); nil means the default name
}

// Camera is one entry of GET /api/cameras. It carries no address or secret.
type Camera struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Type  string `json:"type"`
	Codec string `json:"codec"`
	Lens  string `json:"lens,omitempty"` // v380 only: top | bottom | both
	Grid  string `json:"grid"`
	Full  string `json:"full"`
	Reach string `json:"reach"` // online | refused | offline | unknown
	State string `json:"state"` // ok | login_rejected
	Wait  int    `json:"wait"`  // seconds before a cold stream may log in (block time left if login_rejected)
}

// New returns the gateway's handler:
//
//	POST /api/login, POST /api/logout
//	GET|POST /api/setup (no session; POST only from an allowed network)
//	POST /api/settings/password, PUT /api/settings/site (session, allowed network)
//	GET  /api/settings/site (session)
//	GET  /api/settings/cameras (session); PUT|DELETE /api/settings/cameras/{id},
//	POST /api/settings/cameras/{id}/enabled, /api/settings/order,
//	     /api/settings/apply, /api/settings/undo (session, allowed network, JSON)
//	GET  /api/cameras, /api/public/viewers (session required)
//	GET  /api/ws?src=  (session required) -> d.WS
//	other /api/ paths  -> 404
//	everything else    -> d.Static, unknown paths -> index.html (no session needed)
//
// With d.FullFrom set, visitors outside it get only the public view (see
// publicOnly), whatever their session.
func New(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", d.Auth.HandleLogin)
	mux.HandleFunc("/api/logout", d.Auth.HandleLogout)
	mux.HandleFunc("/api/setup", d.setup)
	mux.Handle("/api/settings/password", d.Auth.Require(d.writeGuard(d.Auth.HandleChangePassword)))
	mux.Handle("GET /api/settings/site", d.Auth.Require(http.HandlerFunc(d.siteGet)))
	mux.Handle("PUT /api/settings/site", d.Auth.Require(d.writeGuard(d.siteSet)))
	mux.Handle("GET /api/settings/cameras", d.Auth.Require(http.HandlerFunc(d.settingsList)))
	mux.Handle("PUT /api/settings/cameras/{id}", d.Auth.Require(d.writeGuard(d.settingsPut)))
	mux.Handle("DELETE /api/settings/cameras/{id}", d.Auth.Require(d.writeGuard(d.settingsDelete)))
	mux.Handle("POST /api/settings/cameras/{id}/enabled", d.Auth.Require(d.writeGuard(d.settingsEnabled)))
	mux.Handle("POST /api/settings/order", d.Auth.Require(d.writeGuard(d.settingsOrder)))
	mux.Handle("POST /api/settings/apply", d.Auth.Require(d.writeGuard(d.settingsApply)))
	mux.Handle("POST /api/settings/undo", d.Auth.Require(d.writeGuard(d.settingsUndo)))
	mux.Handle("/api/cameras", d.Auth.Require(http.HandlerFunc(d.cameras)))
	pub := newPublic(d)
	mux.HandleFunc("GET /api/public", pub.list)
	mux.HandleFunc("GET /api/public/ws", pub.ws)
	mux.Handle("GET /api/public/viewers", d.Auth.Require(http.HandlerFunc(pub.viewersGet)))
	mux.Handle("GET /api/groups", d.Auth.Require(http.HandlerFunc(d.groupsList)))
	mux.Handle("POST /api/groups", d.Auth.Require(d.writeGuard(d.groupsCreate)))
	mux.Handle("POST /api/groups/public", d.Auth.Require(d.writeGuard(d.groupsPublic)))
	mux.Handle("POST /api/groups/order", d.Auth.Require(d.writeGuard(d.groupsOrder)))
	mux.Handle("PUT /api/groups/{id}", d.Auth.Require(d.writeGuard(d.groupsUpdate)))
	mux.Handle("DELETE /api/groups/{id}", d.Auth.Require(d.writeGuard(d.groupsDelete)))
	mux.Handle("/api/ws", d.Auth.Require(d.WS))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	mux.Handle("/", spa(d.Static, d.siteName, d.publicName))
	return withBuild(pageBuild(d.Static), publicOnly(d.FullFrom, d.Static, mux))
}

// pageAsset finds the files index.html loads from /assets/ (script and
// stylesheet; the build tool names them after their content, so any change
// to the page gives a new name).
var pageAsset = regexp.MustCompile(`\s(?:src|href)="/assets/([A-Za-z0-9._-]+)"`)

// pageBuild names the page build the gateway serves: the /assets/ files of
// index.html in order, space-separated, or "" when there are none (no
// build, or a test page). The page reads the same names from its document.
func pageBuild(fsys fs.FS) string {
	if fsys == nil {
		return ""
	}
	b, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return ""
	}
	var names []string
	for _, m := range pageAsset.FindAllSubmatch(b, -1) {
		names = append(names, string(m[1]))
	}
	return strings.Join(names, " ")
}

// withBuild names the page build on every API reply, so an open page can
// tell that the gateway now serves a newer one and reload itself.
func withBuild(build string, next http.Handler) http.Handler {
	if build == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("X-Cctv-Build", build)
		}
		next.ServeHTTP(w, r)
	})
}

// setup: GET needs no checks; POST only from an allowed network, JSON only.
func (d Deps) setup(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		d.writeGuard(d.Auth.HandleSetup)(w, r)
		return
	}
	d.Auth.HandleSetup(w, r)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
}

func (d Deps) cameras(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	active := d.Live.Current().Active
	out := make([]Camera, 0, len(active))
	for _, c := range active {
		out = append(out, d.cameraView(c))
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// cameraView is one camera's entry for the page: no address, no secret.
func (d Deps) cameraView(c config.Camera) Camera {
	streams := c.Streams() // one stream per camera
	names := make([]string, len(streams))
	for i, s := range streams {
		names[i] = s.Name
	}
	st := d.Hub.State(c.ID, names)
	state := "ok"
	if st.Rejected {
		state = "login_rejected"
	}
	rs := "unknown"
	if d.Reach != nil {
		rs = d.Reach.Get(c.ID)
	}
	lens := ""
	if c.Type == "v380" {
		lens = c.Lens()
	}
	return Camera{
		ID: c.ID, Label: c.Label, Type: c.Type, Codec: streams[0].Codec, Lens: lens,
		Grid: c.GridStream(), Full: c.FullStream(),
		Reach: rs, State: state, Wait: ceilSeconds(st.Wait),
	}
}

func ceilSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int(math.Ceil(d.Seconds()))
}

// staticTypes covers extensions Go's mime table lacks (it would sniff
// text/plain for these).
var staticTypes = map[string]string{
	".webmanifest": "application/manifest+json",
}

// spa serves files from fsys; any path that is not a file gets index.html,
// so client-side routes survive a reload. index.html and the web app
// manifest carry the site name; /public's index.html carries publicName.
func spa(fsys fs.FS, siteName, publicName func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if st, err := fs.Stat(fsys, name); err == nil && !st.IsDir() {
				if name == "manifest.webmanifest" && manifest(w, fsys, name, siteName()) {
					return
				}
				if ct, ok := staticTypes[path.Ext(name)]; ok {
					w.Header().Set("Content-Type", ct) // ServeFileFS keeps a set type
				}
				http.ServeFileFS(w, r, fsys, name)
				return
			}
		}
		b, err := fs.ReadFile(fsys, "index.html")
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "frontend not built (run scripts/build.sh)", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		title := siteName
		if name == "public" {
			title = publicName
		}
		_, _ = w.Write(withSiteName(b, title()))
	})
}
