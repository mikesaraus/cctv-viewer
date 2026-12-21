// Package groups keeps the layout groups: named views that each pick some
// cameras, put them in an order and choose a grid size. One group at most is
// public (shown at /public without a login). They live in layouts.json next
// to cameras.conf (mode 600, written atomically); a change never touches
// go2rtc.
package groups

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"cctv-viewer/internal/atomicfile"
)

// Layout is a grid size: All (0, JSON "all") or 1, 4, 9 or 16 cameras.
type Layout int

// All shows every camera of the group on one page.
const All Layout = 0

// Valid reports whether l is one of the grid sizes the page offers.
func (l Layout) Valid() bool { return l == All || l == 1 || l == 4 || l == 9 || l == 16 }

func (l Layout) MarshalJSON() ([]byte, error) {
	if l == All {
		return []byte(`"all"`), nil
	}
	return json.Marshal(int(l))
}

func (l *Layout) UnmarshalJSON(b []byte) error {
	if string(b) == `"all"` {
		*l = All
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil || n == 0 || !Layout(n).Valid() {
		return fmt.Errorf("layout must be \"all\", 1, 4, 9 or 16")
	}
	*l = Layout(n)
	return nil
}

// Group is one layout group. ID is made from the name at creation and stays
// fixed on rename.
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Cameras []string `json:"cameras"` // camera ids, display order
	Layout  Layout   `json:"layout"`
}

// Data is the whole file.
type Data struct {
	Groups    []Group `json:"groups"`
	Public    string  `json:"public"`    // a group id, or "" for no public view
	PublicMax int     `json:"publicMax"` // most public viewers at once
}

// PublicGroup returns the public group, if there is one.
func (d Data) PublicGroup() (Group, bool) {
	if d.Public == "" {
		return Group{}, false
	}
	for _, g := range d.Groups {
		if g.ID == d.Public {
			return g, true
		}
	}
	return Group{}, false
}

// Visible returns g's cameras that are known and active, in g's order: a
// camera removed or switched off in Settings simply drops out.
func Visible(g Group, active func(string) bool) []string {
	out := []string{}
	for _, id := range g.Cameras {
		if active(id) {
			out = append(out, id)
		}
	}
	return out
}

const (
	// DefaultPublicMax is the public viewer cap of a new file.
	DefaultPublicMax = 10
	maxPublicMax     = 50
	maxName          = 40
)

// FieldError is a bad value in one field of a request.
type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

// ErrNotFound is an unknown group id.
var ErrNotFound = errors.New("no such layout group")

// ErrStale is a reorder that does not list exactly the current groups: the
// page's list is out of date (a layout was made or deleted elsewhere).
var ErrStale = errors.New("the list of layouts has changed")

// Store holds the groups in memory and writes every change to its file.
type Store struct {
	// Warn is set when the file existed but could not be read; the store
	// then starts empty and the caller logs it.
	Warn error

	path    string
	mu      sync.Mutex
	d       Data
	version uint64 // counts writes, so readers can cache what they derive
}

// Open reads path. A missing file is an empty store; an unreadable or
// invalid one is too, with Warn set: a broken layouts file never stops the
// cameras.
func Open(path string) (*Store, error) {
	s := &Store{path: path, d: Data{Groups: []Group{}, PublicMax: DefaultPublicMax}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		s.Warn = err
		return s, nil
	}
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		s.Warn = fmt.Errorf("%s: %w", path, err)
		return s, nil
	}
	if d.Groups == nil {
		d.Groups = []Group{}
	}
	if d.PublicMax < 1 || d.PublicMax > maxPublicMax {
		d.PublicMax = DefaultPublicMax
	}
	if _, ok := d.PublicGroup(); !ok {
		d.Public = ""
	}
	s.d = d
	return s, nil
}

// Version changes with every write: equal versions mean equal data.
func (s *Store) Version() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Get returns a copy of the data.
func (s *Store) Get() Data {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.d)
}

func clone(d Data) Data {
	out := d
	out.Groups = make([]Group, len(d.Groups))
	for i, g := range d.Groups {
		g.Cameras = slices.Clone(g.Cameras)
		if g.Cameras == nil {
			g.Cameras = []string{}
		}
		out.Groups[i] = g
	}
	return out
}

// Create adds a group. known reports whether a camera id exists.
func (s *Store) Create(name string, cams []string, l Layout, known func(string) bool) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, err := s.check("", name, cams, l, known)
	if err != nil {
		return Data{}, err
	}
	next := clone(s.d)
	next.Groups = append(next.Groups, Group{ID: s.newID(name), Name: name, Cameras: slices.Clone(cams), Layout: l})
	return s.commit(next)
}

// Update replaces a group's name, cameras and layout.
func (s *Store) Update(id, name string, cams []string, l Layout, known func(string) bool) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return Data{}, ErrNotFound
	}
	name, err := s.check(id, name, cams, l, known)
	if err != nil {
		return Data{}, err
	}
	next := clone(s.d)
	next.Groups[i] = Group{ID: id, Name: name, Cameras: slices.Clone(cams), Layout: l}
	return s.commit(next)
}

// Delete removes a group; if it was public, nothing is public any more.
func (s *Store) Delete(id string) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return Data{}, ErrNotFound
	}
	next := clone(s.d)
	next.Groups = slices.Delete(next.Groups, i, i+1)
	if next.Public == id {
		next.Public = ""
	}
	return s.commit(next)
}

// SetPublic makes group id public ("" for none) and, if max is not 0, sets
// the public viewer cap (1-50).
// SetMax changes only the public viewer limit (1 to maxPublicMax).
func (s *Store) SetMax(max int) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if max < 1 || max > maxPublicMax {
		return Data{}, &FieldError{"publicMax", fmt.Sprintf("must be 1 to %d", maxPublicMax)}
	}
	next := clone(s.d)
	next.PublicMax = max
	return s.commit(next)
}

func (s *Store) SetPublic(id string, max int) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" && s.index(id) < 0 {
		return Data{}, ErrNotFound
	}
	if max != 0 && (max < 1 || max > maxPublicMax) {
		return Data{}, &FieldError{"publicMax", fmt.Sprintf("must be 1 to %d", maxPublicMax)}
	}
	next := clone(s.d)
	next.Public = id
	if max != 0 {
		next.PublicMax = max
	}
	return s.commit(next)
}

// Prune drops camera ids that known no longer has from every group, so a
// new camera given a deleted camera's id does not rejoin its old layouts.
// A group left with no cameras stays (and stays public). Nothing is written
// when nothing changes. It returns what it dropped, one "Name: id, id" per
// group, for the log.
func (s *Store) Prune(known func(string) bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, dropped := clone(s.d), []string(nil)
	for i, g := range next.Groups {
		var gone []string
		keep := slices.DeleteFunc(slices.Clone(g.Cameras), func(id string) bool {
			if known(id) {
				return false
			}
			gone = append(gone, id)
			return true
		})
		if len(gone) > 0 {
			next.Groups[i].Cameras = keep
			dropped = append(dropped, g.Name+": "+strings.Join(gone, ", "))
		}
	}
	if len(dropped) == 0 {
		return nil, nil
	}
	if _, err := s.commit(next); err != nil {
		return nil, err
	}
	return dropped, nil
}

// Reorder puts the groups in the order of ids, which must name every group
// once (else ErrStale). The View menu lists them in this order.
func (s *Store) Reorder(ids []string) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) != len(s.d.Groups) {
		return Data{}, ErrStale
	}
	cur := clone(s.d)
	next := cur
	next.Groups = make([]Group, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		j := s.index(id)
		if j < 0 || seen[id] {
			return Data{}, ErrStale
		}
		seen[id] = true
		next.Groups = append(next.Groups, cur.Groups[j])
	}
	return s.commit(next)
}

// commit writes next and, only if that worked, makes it current.
func (s *Store) commit(next Data) (Data, error) {
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return Data{}, err
	}
	if err := atomicfile.Write(s.path, append(b, '\n')); err != nil {
		return Data{}, err
	}
	s.d = next
	s.version++
	return clone(next), nil
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.d.Groups, func(g Group) bool { return g.ID == id })
}

// check validates a group (self is its own id on update, "" on create) and
// returns the trimmed name.
func (s *Store) check(self, name string, cams []string, l Layout, known func(string) bool) (string, error) {
	name = strings.TrimSpace(name)
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return "", &FieldError{"name", "give the layout a name"}
	case n > maxName:
		return "", &FieldError{"name", fmt.Sprintf("at most %d characters", maxName)}
	}
	for _, g := range s.d.Groups {
		if g.ID != self && strings.EqualFold(g.Name, name) {
			return "", &FieldError{"name", "another layout has this name"}
		}
	}
	seen := map[string]bool{}
	for _, c := range cams {
		if seen[c] {
			return "", &FieldError{"cameras", "a camera is listed twice"}
		}
		seen[c] = true
		if !known(c) {
			return "", &FieldError{"cameras", "unknown camera " + c}
		}
	}
	if !l.Valid() {
		return "", &FieldError{"layout", "must be all, 1, 4, 9 or 16"}
	}
	return name, nil
}

// newID makes a unique slug from name: lowercase a-z, 0-9 and '-'.
func (s *Store) newID(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	base := strings.TrimSuffix(b.String(), "-")
	if base == "" {
		base = "layout"
	}
	id := base
	for n := 2; s.index(id) >= 0; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}
