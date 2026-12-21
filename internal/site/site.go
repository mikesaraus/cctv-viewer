// Package site keeps the site name (the page's tab title, its headings and
// the installed app's name) and the public view's name (the /public page's
// tab title and heading; blank means the site name). They live in site.json
// next to cameras.conf (mode 600, written atomically).
package site

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"cctv-viewer/internal/atomicfile"
)

// DefaultName is the name until one is set, and again after it is cleared.
const DefaultName = "CCTV Viewer"

// MaxName is the longest name, in characters.
const MaxName = 40

// InvalidError is a name that is too long or holds control characters;
// Field is "name" or "publicName" and Message says why, for the person who
// typed it.
type InvalidError struct{ Field, Message string }

func (e *InvalidError) Error() string { return e.Field + ": " + e.Message }

type data struct {
	Name       string `json:"name"`
	PublicName string `json:"publicName,omitempty"`
}

// Store holds the name in memory and writes every change to its file.
type Store struct {
	// Warn is set when the file existed but could not be read; the store
	// then uses the default name and the caller logs it.
	Warn error

	path   string
	mu     sync.Mutex
	name   string
	public string // "" = the site name
}

// Open reads path. A missing, unreadable or invalid file gives the default
// name (with Warn set for the last two): it never stops the cameras.
func Open(path string) *Store {
	s := &Store{path: path, name: DefaultName}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	if err != nil {
		s.Warn = err
		return s
	}
	var d data
	if err := json.Unmarshal(b, &d); err != nil {
		s.Warn = fmt.Errorf("%s: %w", path, err)
		return s
	}
	n, err := clean(d.Name, "name")
	if err != nil {
		s.Warn = fmt.Errorf("%s: %w", path, err)
		return s
	}
	s.name = n
	pub, err := cleanPublic(d.PublicName)
	if err != nil {
		s.Warn = fmt.Errorf("%s: %w", path, err)
		return s
	}
	s.public = pub
	return s
}

// Name returns the current name.
func (s *Store) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name
}

// PublicName returns the name the public view shows: its own, or the site
// name when none is set.
func (s *Store) PublicName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.public == "" {
		return s.name
	}
	return s.public
}

// PublicSetting returns the public view's own name, "" when it uses the
// site name.
func (s *Store) PublicSetting() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.public
}

// SetName trims and saves name (blank means DefaultName) and returns what
// was saved; the public name stays. A name that is not valid leaves the old
// one in place.
func (s *Store) SetName(name string) (string, error) {
	n, _, err := s.Set(name, s.PublicSetting())
	return n, err
}

// Set trims and saves both names (a blank name means DefaultName, a blank
// public name means "use the site name") and returns what was saved. If
// either is not valid nothing changes.
func (s *Store) Set(name, public string) (string, string, error) {
	n, err := clean(name, "name")
	if err != nil {
		return "", "", err
	}
	pub, err := cleanPublic(public)
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.MarshalIndent(data{Name: n, PublicName: pub}, "", "  ")
	if err != nil {
		return "", "", err
	}
	if err := atomicfile.Write(s.path, append(b, '\n')); err != nil {
		return "", "", err
	}
	s.name, s.public = n, pub
	return n, pub, nil
}

func cleanPublic(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", nil
	}
	return clean(name, "publicName")
}

func clean(name, field string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return DefaultName, nil
	}
	if utf8.RuneCountInString(name) > MaxName {
		return "", &InvalidError{field, fmt.Sprintf("at most %d characters", MaxName)}
	}
	if strings.ContainsFunc(name, unicode.IsControl) || !utf8.ValidString(name) {
		return "", &InvalidError{field, "no line breaks or control characters"}
	}
	return name, nil
}
