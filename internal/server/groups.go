package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"cctv-viewer/internal/groups"
	"cctv-viewer/internal/live"
)

// groupsView is the body of GET /api/groups and of every group write.
// Cameras removed from cameras.conf are left out, so a page only ever sends
// back ids that exist.
type groupsView struct {
	Groups    []groups.Group `json:"groups"`
	Public    string         `json:"public"`
	PublicMax int            `json:"publicMax"`
	CanEdit   bool           `json:"canEdit"`
}

type groupBody struct {
	Name    string          `json:"name"`
	Cameras []string        `json:"cameras"`
	Layout  json.RawMessage `json:"layout"`
}

// publicBody: id switches the public layout ("" for none); without id only
// publicMax changes, so a stale page can't switch a layout public again.
type publicBody struct {
	ID        *string `json:"id"`
	PublicMax int     `json:"publicMax"`
}

// known reports whether a camera id is in cameras.conf (on or off).
func (d Deps) known() func(string) bool {
	ids := map[string]bool{}
	for _, c := range d.Live.Current().Cams {
		ids[c.ID] = true
	}
	return func(id string) bool { return ids[id] }
}

// PruneLayouts drops cameras that are neither saved nor running from the
// layout groups, so a new camera given a deleted one's id starts in no
// layout. A removal still waiting for Apply is kept: Undo can bring it back.
// Called after an Apply and at startup; logs what it dropped.
func PruneLayouts(l *live.Manager, gs *groups.Store, logf func(string, ...any)) {
	ids := map[string]bool{}
	saved, _ := l.Saved()
	for _, c := range append(saved, l.Current().Cams...) {
		ids[c.ID] = true
	}
	dropped, err := gs.Prune(func(id string) bool { return ids[id] })
	if logf == nil {
		return
	}
	if err != nil {
		logf("layouts: cannot drop removed cameras: %v", err)
	} else if len(dropped) > 0 {
		logf("layouts: dropped removed cameras: %s", strings.Join(dropped, "; "))
	}
}

func (d Deps) groupsView(r *http.Request, data groups.Data) groupsView {
	known := d.known()
	for i := range data.Groups {
		data.Groups[i].Cameras = groups.Visible(data.Groups[i], known)
	}
	return groupsView{Groups: data.Groups, Public: data.Public, PublicMax: data.PublicMax, CanEdit: allowed(r, d.SettingsFrom)}
}

func (d Deps) groupsList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSONBody(w, http.StatusOK, d.groupsView(r, d.Groups.Get()))
}

// decodeGroup reads a create/update body; a bad layout is a field error.
func decodeGroup(w http.ResponseWriter, r *http.Request) (groupBody, groups.Layout, bool) {
	var b groupBody
	if !decodeBody(w, r, &b) {
		return b, 0, false
	}
	var l groups.Layout
	if err := json.Unmarshal(b.Layout, &l); err != nil {
		writeInvalid(w, "layout", "must be all, 1, 4, 9 or 16")
		return b, 0, false
	}
	if b.Cameras == nil {
		b.Cameras = []string{}
	}
	return b, l, true
}

func (d Deps) groupsCreate(w http.ResponseWriter, r *http.Request) {
	b, l, ok := decodeGroup(w, r)
	if !ok {
		return
	}
	data, err := d.Groups.Create(b.Name, b.Cameras, l, d.known())
	d.groupsAnswer(w, r, "create", data, err)
}

func (d Deps) groupsUpdate(w http.ResponseWriter, r *http.Request) {
	b, l, ok := decodeGroup(w, r)
	if !ok {
		return
	}
	data, err := d.Groups.Update(r.PathValue("id"), b.Name, b.Cameras, l, d.known())
	d.groupsAnswer(w, r, "edit", data, err)
}

func (d Deps) groupsDelete(w http.ResponseWriter, r *http.Request) {
	data, err := d.Groups.Delete(r.PathValue("id"))
	d.groupsAnswer(w, r, "delete", data, err)
}

func (d Deps) groupsPublic(w http.ResponseWriter, r *http.Request) {
	var b publicBody
	if !decodeBody(w, r, &b) {
		return
	}
	var data groups.Data
	var err error
	switch {
	case b.ID != nil:
		data, err = d.Groups.SetPublic(*b.ID, b.PublicMax)
	case b.PublicMax != 0:
		data, err = d.Groups.SetMax(b.PublicMax)
	default:
		writeInvalid(w, "id", "give id or publicMax")
		return
	}
	d.groupsAnswer(w, r, "public", data, err)
}

// groupsOrder: POST /api/groups/order {"ids"} sets the View menu's order;
// a list that is not exactly the current layouts is 409 conflict.
func (d Deps) groupsOrder(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IDs []string `json:"ids"`
	}
	if !decodeBody(w, r, &b) {
		return
	}
	data, err := d.Groups.Reorder(b.IDs)
	d.groupsAnswer(w, r, "order", data, err)
}

func (d Deps) groupsAnswer(w http.ResponseWriter, r *http.Request, op string, data groups.Data, err error) {
	var fe *groups.FieldError
	switch {
	case err == nil:
		if d.Logf != nil {
			d.Logf("layouts: %s: saved, no go2rtc restart needed", op)
		}
		d.groupsList(w, r)
	case errors.As(err, &fe):
		writeInvalid(w, fe.Field, fe.Message)
	case errors.Is(err, groups.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, groups.ErrStale):
		writeError(w, http.StatusConflict, "conflict")
	default:
		if d.Logf != nil {
			d.Logf("layouts: %s: %v", op, err)
		}
		writeError(w, http.StatusInternalServerError, "save_failed")
	}
}
