package server

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"

	"cctv-viewer/internal/config"
	"cctv-viewer/internal/live"
	"cctv-viewer/internal/secrets"
)

const maxSettingsBody = 8 << 10

func writeJSONBody(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeInvalid(w http.ResponseWriter, field, msg string) {
	writeJSONBody(w, http.StatusBadRequest, map[string]string{"error": "invalid", "field": field, "message": msg})
}

// writeGuard wraps a write route: network check, then Content-Type JSON.
func (d Deps) writeGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r, d.SettingsFrom) {
			writeError(w, http.StatusForbidden, "settings_not_allowed_here")
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
			return
		}
		next(w, r)
	}
}

type loginView struct {
	Set bool `json:"set"`
}

type settingsCam struct {
	ID      string    `json:"id"`
	Type    string    `json:"type"`
	Address string    `json:"address"`
	Label   string    `json:"label"`
	Enabled bool      `json:"enabled"`
	Quality string    `json:"quality,omitempty"`
	Device  string    `json:"device,omitempty"`
	Lens    string    `json:"lens,omitempty"`
	Port    int       `json:"port"`
	Probe   int       `json:"probe"`
	Login   loginView `json:"login"`
}

type removedCam struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Type  string `json:"type"`
}

// pendingView is what is saved but not running yet: one kind per camera id
// ("new", "changed" or "removed"), and the removed cameras, which the saved
// list no longer has.
type pendingView struct {
	Count   int               `json:"count"`
	Cameras map[string]string `json:"cameras"`
	Removed []removedCam      `json:"removed"`
}

type settingsView struct {
	CanEdit  bool          `json:"canEdit"`
	Comments bool          `json:"comments"`
	Decoder  bool          `json:"decoder"`
	Cameras  []settingsCam `json:"cameras"`
	Pending  pendingView   `json:"pending"`
}

// view is the saved camera list (what is on disk), with what is still
// waiting for Apply.
func (d Deps) view(r *http.Request) settingsView {
	cams, sec, comments, p := d.Live.View() // one consistent reading
	v := settingsView{CanEdit: allowed(r, d.SettingsFrom), Comments: comments, Decoder: d.Live.HasDecoder(),
		Cameras: make([]settingsCam, 0, len(cams)),
		Pending: pendingView{Count: p.Count, Cameras: p.Cameras, Removed: make([]removedCam, 0, len(p.Removed))}}
	for _, c := range p.Removed {
		v.Pending.Removed = append(v.Pending.Removed, removedCam{ID: c.ID, Label: c.Label, Type: c.Type})
	}
	for _, c := range cams {
		sc := settingsCam{ID: c.ID, Type: c.Type, Address: c.Address, Label: c.Label, Enabled: c.Enabled,
			Port: c.Port, Probe: c.ProbePort, Login: loginView{Set: secrets.HasLogin(sec, c)}}
		switch c.Type {
		case "tapo":
			sc.Quality = c.Options["quality"]
		case "v380":
			sc.Device = c.Options["device"]
			sc.Lens = c.Lens()
		}
		v.Cameras = append(v.Cameras, sc)
	}
	return v
}

func (d Deps) settingsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	writeJSONBody(w, http.StatusOK, d.view(r))
}

// putBody is one camera form. Create is true when the form adds a camera: an
// existing id is then refused instead of edited. Without it, an unknown id is
// still created (kept for older callers and tests; the page always sends it).
type putBody struct {
	Create  bool    `json:"create"`
	NewID   *string `json:"newId"`
	Type    string  `json:"type"`
	Address string  `json:"address"`
	Label   string  `json:"label"`
	Quality *string `json:"quality"`
	Device  *string `json:"device"`
	Lens    *string `json:"lens"`
	Port    int     `json:"port"`
	Probe   int     `json:"probe"`
	Login   *struct {
		User     *string `json:"user"`
		Password *string `json:"password"`
	} `json:"login"`
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSettingsBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	if dec.More() {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

// apply saves one change and answers with the new list or the mapped error.
// A change that needs a go2rtc restart waits for POST /api/settings/apply.
func (d Deps) apply(w http.ResponseWriter, r *http.Request, ch live.Change) {
	d.answer(w, r, d.Live.Save(ch))
}

// settingsApply starts every saved change, with one restart per go2rtc.
func (d Deps) settingsApply(w http.ResponseWriter, r *http.Request) {
	err := d.Live.ApplyPending()
	if err == nil && d.Groups != nil {
		PruneLayouts(d.Live, d.Groups, d.Logf)
	}
	d.answer(w, r, err)
}

// settingsUndo puts the saved list back to what is running.
func (d Deps) settingsUndo(w http.ResponseWriter, r *http.Request) {
	d.answer(w, r, d.Live.Undo())
}

// answer writes the camera list, or the error mapped to a status.
func (d Deps) answer(w http.ResponseWriter, r *http.Request, err error) {
	var fe *config.FieldError
	switch {
	case err == nil:
		writeJSONBody(w, http.StatusOK, d.view(r))
	case errors.As(err, &fe):
		writeInvalid(w, fe.Field, fe.Msg)
	case errors.Is(err, live.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	default:
		if !errors.Is(err, live.ErrApplyFailed) && d.Logf != nil {
			d.Logf("settings: apply: %v", err)
		}
		writeError(w, http.StatusInternalServerError, "apply_failed")
	}
}

func (d Deps) settingsPut(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var b putBody
	if !decodeBody(w, r, &b) {
		return
	}
	// The saved list: the one the change is checked against (a camera added
	// but not applied is in it; one whose removal is pending is not).
	saved, _ := d.Live.Saved()
	var stored *config.Camera
	for _, c := range saved {
		if c.ID == id {
			c := c
			stored = &c
			break
		}
	}
	cam := config.Camera{ID: id, Type: b.Type, Address: b.Address, Label: b.Label,
		Port: b.Port, ProbePort: b.Probe, Enabled: true, Options: map[string]string{}}
	ch := live.Change{}
	if stored != nil && b.Create {
		writeInvalid(w, "id", "Another camera already has this id.")
		return
	}
	if stored != nil {
		if b.Type != stored.Type {
			writeInvalid(w, "type", "type can't be changed")
			return
		}
		ch.OldID = id
		cam.Enabled = stored.Enabled
		if b.NewID != nil && *b.NewID != "" {
			cam.ID = *b.NewID
		}
	}
	for k, v := range map[string]*string{"quality": b.Quality, "device": b.Device, "lens": b.Lens} {
		if v != nil {
			cam.Options[k] = *v
		}
	}
	if b.Login != nil {
		// A blank value means keep (the form sends blank fields).
		if u := b.Login.User; u != nil && *u != "" {
			ch.Login.User = u
		}
		if p := b.Login.Password; p != nil && *p != "" {
			ch.Login.Password = p
		}
	}
	ch.Upsert = &cam
	d.apply(w, r, ch)
}

func (d Deps) settingsDelete(w http.ResponseWriter, r *http.Request) {
	d.apply(w, r, live.Change{Delete: r.PathValue("id")})
}

func (d Deps) settingsEnabled(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeBody(w, r, &b) {
		return
	}
	if b.Enabled == nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	d.apply(w, r, live.Change{Enable: &live.Enable{ID: r.PathValue("id"), On: *b.Enabled}})
}

// settingsOrder: the page's drag and drop. Body {"ids": [...]}, the cameras
// in their new order (all of them, or the ones the grid shows).
func (d Deps) settingsOrder(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []string `json:"ids"`
	}
	if !decodeBody(w, r, &b) {
		return
	}
	if b.IDs == nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	d.apply(w, r, live.Change{Order: b.IDs})
}
