package logfile

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestOpenCreatesPrivateFileAndAppends(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	for _, line := range []string{"one\n", "two\n"} {
		f, err := Open(p, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(line)
		f.Close()
	}
	b, _ := os.ReadFile(p)
	if string(b) != "one\ntwo\n" {
		t.Errorf("content %q", b)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
}

func TestOpenTightensAnExistingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	os.WriteFile(p, []byte("old\n"), 0o644)
	f, err := Open(p, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
}

func TestOpenMovesABigFileAside(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	os.WriteFile(p, bytes.Repeat([]byte("x"), 100), 0o600)
	os.WriteFile(p+".1", []byte("older"), 0o600)
	f, err := Open(p, 50)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("new\n")
	f.Close()
	if b, _ := os.ReadFile(p); string(b) != "new\n" {
		t.Errorf("current %q", b)
	}
	if b, _ := os.ReadFile(p + ".1"); len(b) != 100 {
		t.Errorf("previous has %d bytes, want the 100 moved aside (the older one replaced)", len(b))
	}
}

func TestPrefixTagsEveryLine(t *testing.T) {
	var b bytes.Buffer
	w := Prefix(&b, "[go2rtc-v380] ")
	w.Write([]byte("a\nb\n"))
	w.Write([]byte("c"))
	w.Write([]byte(" d\n"))
	if got := b.String(); got != "[go2rtc-v380] a\n[go2rtc-v380] b\n[go2rtc-v380] c d\n" {
		t.Errorf("got %q", got)
	}
}

func TestLockedKeepsLinesWhole(t *testing.T) {
	var b bytes.Buffer
	w := Locked(&b)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Go(func() {
			for j := 0; j < 50; j++ {
				w.Write([]byte("0123456789\n"))
			}
		})
	}
	wg.Wait()
	for _, l := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		if l != "0123456789" {
			t.Fatalf("mixed line %q", l)
		}
	}
}

func TestPrefixFilterDropsSkippedLines(t *testing.T) {
	var b bytes.Buffer
	w := PrefixFilter(&b, "[x] ", func(line []byte) bool { return bytes.Contains(line, []byte("noise")) })
	w.Write([]byte("keep 1\nnoise here\nkeep"))
	w.Write([]byte(" 2\nmore noise\n"))
	if got := b.String(); got != "[x] keep 1\n[x] keep 2\n" {
		t.Errorf("got %q", got)
	}
}
