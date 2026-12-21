package server

import (
	"encoding/json"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"regexp"

	"cctv-viewer/internal/site"
)

type siteBody struct {
	Name       string  `json:"name"`
	PublicName *string `json:"publicName,omitempty"` // nil in a PUT: keep it
}

// siteName is the saved site name, or the default when there is no store.
func (d Deps) siteName() string {
	if d.Site == nil {
		return site.DefaultName
	}
	return d.Site.Name()
}

// publicName is the /public page's name: its own, else the site name.
func (d Deps) publicName() string {
	if d.Site == nil {
		return site.DefaultName
	}
	return d.Site.PublicName()
}

// siteGet: GET /api/settings/site {"name","publicName"} ("" = the site name).
func (d Deps) siteGet(w http.ResponseWriter, _ *http.Request) {
	pub := ""
	if d.Site != nil {
		pub = d.Site.PublicSetting()
	}
	writeJSONBody(w, http.StatusOK, siteBody{Name: d.siteName(), PublicName: &pub})
}

// siteSet: PUT /api/settings/site {"name","publicName"}; a blank name resets
// it, a blank public name follows the site name, no public name keeps it.
func (d Deps) siteSet(w http.ResponseWriter, r *http.Request) {
	var b siteBody
	if !decodeBody(w, r, &b) {
		return
	}
	if d.Site == nil {
		writeError(w, http.StatusInternalServerError, "save_failed")
		return
	}
	pub := d.Site.PublicSetting()
	if b.PublicName != nil {
		pub = *b.PublicName
	}
	name, pub, err := d.Site.Set(b.Name, pub)
	var ie *site.InvalidError
	switch {
	case err == nil:
		if d.Logf != nil {
			d.Logf("settings: site name saved")
		}
		writeJSONBody(w, http.StatusOK, siteBody{Name: name, PublicName: &pub})
	case errors.As(err, &ie):
		writeInvalid(w, ie.Field, ie.Message)
	default:
		if d.Logf != nil {
			d.Logf("settings: site name: %v", err)
		}
		writeError(w, http.StatusInternalServerError, "save_failed")
	}
}

var (
	pageTitle     = regexp.MustCompile(`<title>[^<]*</title>`)
	pageAppleName = regexp.MustCompile(`(<meta name="apple-mobile-web-app-title" content=")[^"]*"`)
)

// withSiteName puts name in index.html's <title> and iOS app title.
func withSiteName(page []byte, name string) []byte {
	esc := html.EscapeString(name)
	page = pageTitle.ReplaceAllLiteral(page, []byte("<title>"+esc+"</title>"))
	return pageAppleName.ReplaceAllFunc(page, func(m []byte) []byte {
		return append(pageAppleName.FindSubmatch(m)[1], []byte(esc+`"`)...)
	})
}

// manifest serves manifest.webmanifest with "name" set to the site name.
func manifest(w http.ResponseWriter, fsys fs.FS, file, name string) bool {
	b, err := fs.ReadFile(fsys, file)
	if err != nil {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return false
	}
	m["name"] = name
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(out)
	return true
}
