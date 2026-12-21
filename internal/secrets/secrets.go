// Package secrets loads and updates the mode-600 secrets file.
package secrets

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"cctv-viewer/internal/atomicfile"
	"cctv-viewer/internal/config"
)

// Load reads KEY=VALUE lines verbatim (no quoting or expansion). It refuses
// a file readable or writable by group/others.
func Load(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("secrets file %s must be mode 600", path)
	}
	m := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSuffix(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("secrets file line %d is malformed", n)
		}
		m[strings.TrimSpace(k)] = v
	}
	return m, sc.Err()
}

// HasLogin reports whether the camera's login keys are all set (non-empty):
// Tapo needs _USER and _PASS, V380 needs _PASS.
func HasLogin(m map[string]string, c config.Camera) bool {
	p := config.EnvPrefix(c.ID)
	if c.Type == "tapo" && m[p+"_USER"] == "" {
		return false
	}
	return m[p+"_PASS"] != ""
}

var updateMu sync.Mutex

// EnsureFile creates the config directory (700) and the secrets file (600)
// if missing, adds a SESSION_KEY (32 random bytes, hex) if it is missing or
// empty, and returns the loaded map.
func EnsureFile(path string) (map[string]string, error) {
	if err := atomicfile.EnsureDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, iofs.ErrNotExist) {
		if err := atomicfile.Write(path, nil); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	m, err := Load(path)
	if err != nil {
		return nil, err
	}
	if m["SESSION_KEY"] == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		return Update(path, map[string]string{"SESSION_KEY": hex.EncodeToString(b)}, nil)
	}
	return m, nil
}

// Update rewrites the file line by line: a key in set has its value replaced
// in place (or is appended), a key in del loses its line, and every other
// line is kept byte for byte, CR included. The file must already exist (see
// EnsureFile). It is written atomically, mode 600, and the new map returned.
func Update(path string, set map[string]string, del []string) (map[string]string, error) {
	updateMu.Lock()
	defer updateMu.Unlock()
	if _, err := Load(path); err != nil { // also refuses a file that is not mode 600
		return nil, err
	}
	for k, v := range set {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "=\r\n") {
			return nil, errors.New("secrets: bad key name")
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("secrets: value for %s must not contain a line break", k)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	drop := map[string]bool{}
	for _, k := range del {
		drop[k] = true
	}
	done := map[string]bool{}
	var out []byte
	for len(raw) > 0 {
		line := raw
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			line, raw = raw[:i+1], raw[i+1:]
		} else {
			raw = nil
		}
		body := strings.TrimRight(string(line), "\r\n")
		ending := string(line[len(body):])
		k, _, ok := strings.Cut(body, "=")
		k = strings.TrimSpace(k)
		if t := strings.TrimSpace(body); !ok || t == "" || strings.HasPrefix(t, "#") {
			out = append(out, line...)
			continue
		}
		if drop[k] {
			continue
		}
		if v, ok := set[k]; ok {
			eq := strings.IndexByte(body, '=')
			out = append(out, body[:eq+1]+v+ending...)
			done[k] = true
			continue
		}
		out = append(out, line...)
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		if !done[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(out, k+"="+set[k]+"\n"...)
	}
	if err := atomicfile.Write(path, out); err != nil {
		return nil, err
	}
	return Load(path)
}

// Environ returns a sorted KEY=VALUE list for a child process.
func Environ(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}
