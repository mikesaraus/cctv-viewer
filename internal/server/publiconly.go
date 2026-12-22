package server

import (
	"io/fs"
	"net/http"
	"net/netip"
	"path"
	"strings"
)

// publicOnly limits visitors outside full (and not on this machine) to the
// public view. They may GET or HEAD:
//
//	/public, /public/                the public page
//	/api/public, /api/public/ws      its camera list and streams
//	files of the built frontend      scripts, styles, icons, manifest
//
// Other pages redirect to /public; other API calls get 403. With no networks
// in full, everyone may use everything (the default).
//
// It looks at r.RemoteAddr only, like the -settings-from check: behind a
// reverse proxy or NAT, every visitor has the proxy's address.
func publicOnly(full []netip.Prefix, static fs.FS, next http.Handler) http.Handler {
	if len(full) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allowed(r, full) {
			next.ServeHTTP(w, r)
			return
		}
		get := r.Method == http.MethodGet || r.Method == http.MethodHead
		// An escaped path (RawPath set) could be routed differently from
		// how it reads here; the public view never needs one.
		plain := r.URL.RawPath == ""
		p := path.Clean("/" + r.URL.Path)
		if get && plain && publicPath(p, static) {
			next.ServeHTTP(w, r)
			return
		}
		if get && !strings.HasPrefix(p, "/api/") && p != "/api" {
			http.Redirect(w, r, "/public", http.StatusFound)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeError(w, http.StatusForbidden, "public_only")
	})
}

// publicPath reports whether a visitor limited to the public view may open
// p. p is already cleaned: "/public/" arrives as "/public", and dot
// segments are resolved, so "/public/../api/cameras" is "/api/cameras".
func publicPath(p string, static fs.FS) bool {
	switch p {
	case "/public", "/api/public", "/api/public/ws":
		return true
	case "/", "/index.html":
		return false // the full viewer's page; /public serves the same file
	}
	if static == nil || strings.HasPrefix(p, "/api/") {
		return false
	}
	st, err := fs.Stat(static, strings.TrimPrefix(p, "/"))
	return err == nil && !st.IsDir()
}
