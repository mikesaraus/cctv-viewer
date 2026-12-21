package secrets

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cctv-viewer/internal/config"
)

func write(t *testing.T, mode os.FileMode, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secrets.env")
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadRejectsGroupReadable(t *testing.T) {
	_, err := Load(write(t, 0o644, "A=b\n"))
	if err == nil || !strings.Contains(err.Error(), "must be mode 600") {
		t.Fatalf("err = %v", err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604} {
		if _, err := Load(write(t, mode, "A=b\n")); err == nil {
			t.Errorf("mode %o accepted", mode)
		}
	}
	if _, err := Load(write(t, 0o600, "A=b\n")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadParsesVerbatim(t *testing.T) {
	m, err := Load(write(t, 0o600, "# c\n\nPAGE_PASSWORD_HASH=$2a$10$abc/def=\nX=a=b\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m["PAGE_PASSWORD_HASH"] != "$2a$10$abc/def=" || m["X"] != "a=b" || len(m) != 2 {
		t.Fatalf("m = %v", m)
	}
}

func TestHasLogin(t *testing.T) {
	tapo := config.Camera{ID: "tc-70", Type: "tapo"}
	v := config.Camera{ID: "v380-152", Type: "v380"}
	if HasLogin(map[string]string{"TC_70_USER": "u"}, tapo) || HasLogin(map[string]string{"TC_70_PASS": "p"}, tapo) {
		t.Error("tapo with one key accepted")
	}
	if HasLogin(map[string]string{"TC_70_USER": "", "TC_70_PASS": "p"}, tapo) {
		t.Error("tapo with empty user accepted")
	}
	if !HasLogin(map[string]string{"TC_70_USER": "u", "TC_70_PASS": "p"}, tapo) {
		t.Error("tapo with both rejected")
	}
	if HasLogin(map[string]string{"V380_152_PASS": ""}, v) || HasLogin(nil, v) {
		t.Error("v380 without pass accepted")
	}
	if !HasLogin(map[string]string{"V380_152_PASS": "p"}, v) {
		t.Error("v380 with pass rejected")
	}
}

func TestEnsureFileCreatesKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cfg", "secrets.env")
	m, err := EnsureFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(m["SESSION_KEY"]) || m["PAGE_PASSWORD_HASH"] != "" || len(m) != 1 {
		t.Errorf("keys %v", len(m))
	}
	st, _ := os.Stat(p)
	ds, _ := os.Stat(filepath.Dir(p))
	if st.Mode().Perm() != 0o600 || ds.Mode().Perm() != 0o700 {
		t.Errorf("modes file %v dir %v", st.Mode().Perm(), ds.Mode().Perm())
	}
	m2, err := EnsureFile(p) // existing key is kept
	if err != nil || m2["SESSION_KEY"] != m["SESSION_KEY"] {
		t.Errorf("second EnsureFile changed the key: %v", err)
	}
}

func TestEnsureFileFillsEmptyKey(t *testing.T) {
	d := filepath.Join(t.TempDir(), "cfg")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "secrets.env")
	if err := os.WriteFile(p, []byte("# note\nSESSION_KEY"+"=\nOTHER=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := EnsureFile(p)
	if err != nil || len(m["SESSION_KEY"]) != 64 || m["OTHER"] != "1" {
		t.Fatalf("m=%d err=%v", len(m), err)
	}
}

func TestUpdateKeepsOtherLines(t *testing.T) {
	in := "# my note\r\nPAGE_PASSWORD_HASH=h-a=b\r\n" + "SESSION_KEY" + "=abc\nA_TOKEN=old\r\nA_NAME=ua\nB_NAME=ub\nB_TOKEN=pb\r\nUNKNOWN = keepme\n\nlast=1"
	p := write(t, 0o600, in)
	m, err := Update(p, map[string]string{"A_TOKEN": "new"}, []string{"B_NAME", "B_TOKEN", "NOT_THERE"})
	if err != nil {
		t.Fatal(err)
	}
	want := "# my note\r\nPAGE_PASSWORD_HASH=h-a=b\r\n" + "SESSION_KEY" + "=abc\nA_TOKEN=new\r\nA_NAME=ua\nUNKNOWN = keepme\n\nlast=1"
	got, _ := os.ReadFile(p)
	if string(got) != want {
		t.Errorf("file:\n%q\nwant\n%q", got, want)
	}
	if m["A_TOKEN"] != "new" || m["B_NAME"] != "" || m["SESSION_KEY"] != "abc" {
		t.Errorf("returned map %v", len(m))
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
}

func TestUpdateAppendsNewKey(t *testing.T) {
	p := write(t, 0o600, "A=1")
	m, err := Update(p, map[string]string{"B": "2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "A=1\nB=2\n" || m["B"] != "2" || m["A"] != "1" {
		t.Errorf("file %q", got)
	}
}

func TestUpdateErrors(t *testing.T) {
	if _, err := Update(filepath.Join(t.TempDir(), "none.env"), map[string]string{"A": "1"}, nil); err == nil {
		t.Error("missing file accepted")
	}
	p := write(t, 0o600, "A=1\n")
	if _, err := Update(p, map[string]string{"A": "x\ny"}, nil); err == nil || strings.Contains(err.Error(), "x") {
		t.Errorf("newline value: %v", err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "A=1\n" {
		t.Errorf("file changed: %q", got)
	}
}

func TestEnvironSorted(t *testing.T) {
	got := Environ(map[string]string{"B": "2", "A": "1"})
	if len(got) != 2 || got[0] != "A=1" || got[1] != "B=2" {
		t.Fatalf("got %v", got)
	}
}

func TestLoadTrimsCR(t *testing.T) {
	m, err := Load(write(t, 0o600, "A=b\r\nC=d\r\n"))
	if err != nil || m["A"] != "b" || m["C"] != "d" {
		t.Fatalf("m=%v err=%v", m, err)
	}
}

func TestLoadMalformed(t *testing.T) {
	for _, c := range []string{"A=b\nSECRETJUNK\n", "A=b\n=v\n"} {
		_, err := Load(write(t, 0o600, c))
		if err == nil || !strings.Contains(err.Error(), "line 2 is malformed") || strings.Contains(err.Error(), "SECRETJUNK") {
			t.Errorf("err = %v", err)
		}
	}
}
