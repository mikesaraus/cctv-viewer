package site

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenMissingFileGivesDefault(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "site.json"))
	if s.Warn != nil {
		t.Fatalf("Warn = %v", s.Warn)
	}
	if got := s.Name(); got != DefaultName || DefaultName != "CCTV Viewer" {
		t.Fatalf("Name() = %q, want %q", got, "CCTV Viewer")
	}
}

func TestSetNameSavesMode600AndReopens(t *testing.T) {
	p := filepath.Join(t.TempDir(), "site.json")
	s := Open(p)
	got, err := s.SetName("  Store & Home  ")
	if err != nil || got != "Store & Home" {
		t.Fatalf("SetName = %q, %v", got, err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, %v", st.Mode().Perm(), err)
	}
	if n := Open(p).Name(); n != "Store & Home" {
		t.Fatalf("reopened Name() = %q", n)
	}
}

func TestSetNameEmptyResetsToDefault(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "site.json"))
	if _, err := s.SetName("Shop"); err != nil {
		t.Fatal(err)
	}
	got, err := s.SetName("   ")
	if err != nil || got != DefaultName || s.Name() != DefaultName {
		t.Fatalf("SetName(blank) = %q, %v; Name() = %q", got, err, s.Name())
	}
}

func TestSetNameRejectsTooLongAndControlChars(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "site.json"))
	for _, bad := range []string{strings.Repeat("é", MaxName+1), "two\nlines", "tab\there"} {
		_, err := s.SetName(bad)
		var ie *InvalidError
		if !errors.As(err, &ie) || ie.Message == "" {
			t.Errorf("SetName(%q) err = %v, want *InvalidError", bad, err)
		}
	}
	if _, err := s.SetName(strings.Repeat("é", MaxName)); err != nil {
		t.Errorf("SetName(%d runes) = %v", MaxName, err)
	}
}

func TestOpenBrokenFileWarnsAndUsesDefault(t *testing.T) {
	p := filepath.Join(t.TempDir(), "site.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(p)
	if s.Warn == nil || s.Name() != DefaultName {
		t.Fatalf("Warn = %v, Name() = %q", s.Warn, s.Name())
	}
}

func TestOpenInvalidStoredNameUsesDefault(t *testing.T) {
	p := filepath.Join(t.TempDir(), "site.json")
	if err := os.WriteFile(p, []byte(`{"name":"bad\u0007name"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(p)
	if s.Name() != DefaultName || s.Warn == nil {
		t.Fatalf("Name() = %q, Warn = %v; want the default and a warning", s.Name(), s.Warn)
	}
}

func TestPublicNameFollowsTheSiteNameUntilSet(t *testing.T) {
	p := filepath.Join(t.TempDir(), "site.json")
	s := Open(p)
	if s.PublicName() != DefaultName || s.PublicSetting() != "" {
		t.Fatalf("new store: PublicName() = %q, PublicSetting() = %q", s.PublicName(), s.PublicSetting())
	}
	if _, _, err := s.Set("Home", "  "); err != nil {
		t.Fatal(err)
	}
	if s.PublicName() != "Home" || s.PublicSetting() != "" {
		t.Fatalf("blank public: PublicName() = %q, PublicSetting() = %q", s.PublicName(), s.PublicSetting())
	}
	name, public, err := s.Set("Home", "  Store Front  ")
	if err != nil || name != "Home" || public != "Store Front" {
		t.Fatalf("Set = %q, %q, %v", name, public, err)
	}
	r := Open(p)
	if r.Warn != nil || r.Name() != "Home" || r.PublicName() != "Store Front" || r.PublicSetting() != "Store Front" {
		t.Fatalf("reopened: %q / %q (%v)", r.Name(), r.PublicName(), r.Warn)
	}
	// SetName alone keeps the public name.
	if _, err := r.SetName("House"); err != nil || r.PublicName() != "Store Front" || Open(p).PublicName() != "Store Front" {
		t.Fatalf("SetName dropped the public name: %q (%v)", r.PublicName(), err)
	}
}

func TestSetRejectsABadPublicNameAndSavesNothing(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "site.json"))
	_, _, err := s.Set("New", "two\nlines")
	var ie *InvalidError
	if !errors.As(err, &ie) || ie.Field != "publicName" {
		t.Fatalf("err = %v, want *InvalidError for publicName", err)
	}
	if _, _, err := s.Set("bad\u0007", "Fine"); !errors.As(err, &ie) || ie.Field != "name" {
		t.Fatalf("err = %v, want *InvalidError for name", err)
	}
	if s.Name() != DefaultName || s.PublicSetting() != "" {
		t.Fatalf("saved anyway: %q / %q", s.Name(), s.PublicSetting())
	}
}

func TestOpenInvalidStoredPublicNameKeepsTheSiteName(t *testing.T) {
	p := filepath.Join(t.TempDir(), "site.json")
	if err := os.WriteFile(p, []byte(`{"name":"Home","publicName":"bad\u0007"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(p)
	if s.Name() != "Home" || s.PublicName() != "Home" || s.Warn == nil {
		t.Fatalf("Name() = %q, PublicName() = %q, Warn = %v", s.Name(), s.PublicName(), s.Warn)
	}
}
