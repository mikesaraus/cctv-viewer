package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteMode600(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	st, _ := os.Stat(p)
	if string(b) != "new" || st.Mode().Perm() != 0o600 {
		t.Errorf("content %q mode %v", b, st.Mode().Perm())
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Errorf("temp file left behind: %v", ents)
	}
}

func TestAtomicWriteLeavesOldFileOnError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if err := Write(p, []byte("new")); err == nil {
		t.Skip("directory not read-only for this user (root?)")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "old" {
		t.Errorf("content %q, want old", b)
	}
}

func TestEnsureDir(t *testing.T) {
	d := filepath.Join(t.TempDir(), "a", "b")
	if err := EnsureDir(d); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(d)
	if st.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
	if err := EnsureDir(d); err != nil {
		t.Errorf("existing 700 dir refused: %v", err)
	}
	w := t.TempDir()
	os.Chmod(w, 0o755)
	if err := EnsureDir(w); err == nil {
		t.Error("0755 dir accepted")
	}
}

// After the rename, the directory is fsynced too, so the new name survives a
// power cut (SD cards on small boards).
func TestAtomicWriteSyncsTheDirectoryAfterTheRename(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	var synced []string
	old := syncDir
	syncDir = func(d string) error {
		b, err := os.ReadFile(p)
		if err != nil || string(b) != "new" {
			t.Errorf("directory synced before the rename: %q %v", b, err)
		}
		synced = append(synced, d)
		return nil
	}
	defer func() { syncDir = old }()
	if err := Write(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 1 || synced[0] != dir {
		t.Errorf("synced %q, want [%s]", synced, dir)
	}
}
