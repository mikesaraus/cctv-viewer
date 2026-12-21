// Package config parses cameras.conf.
package config

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Camera struct {
	ID, Type, Address, Label string
	Port                     int // stream port: Tapo RTSP 554, V380 8800 (option port=)
	// ProbePort is what the reach probe connects to (option probe=). Tapo
	// default 2020 (ONVIF), never the RTSP port: Tapo cameras lock their login
	// after repeated RTSP connections. V380 default: Port.
	ProbePort int
	Options   map[string]string
	Enabled   bool // false for a "#off " line: kept in the file, left out of everything else
}

// FieldError is a validation failure on one camera field. Msg names the
// field, never a value that could be a secret.
type FieldError struct{ Field, Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Stream is a camera's one go2rtc stream (grid and full screen share it).
// Codec is "h264" or "h265".
type Stream struct{ Name, CameraID, Codec string }

// optionKeys are the options each camera type accepts; others are errors, so
// a typo like qualty=hd cannot silently leave a default in place.
var optionKeys = map[string]map[string]bool{
	"tapo": {"port": true, "probe": true, "quality": true},
	"v380": {"port": true, "probe": true, "device": true, "user": true, "lens": true},
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
var digitsRe = regexp.MustCompile(`^[0-9]+$`)

func Load(path string) ([]Camera, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Parse(f)
}

func Parse(r io.Reader) ([]Camera, error) {
	var cams []Camera
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		enabled := true
		if rest, ok := strings.CutPrefix(line, offPrefix); ok {
			line, enabled = strings.TrimSpace(rest), false
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("line %d: duplicate id %q", n, c.ID)
		}
		seen[c.ID] = true
		c.Enabled = enabled
		cams = append(cams, c)
	}
	return cams, sc.Err()
}

// fields splits on whitespace; double-quoted fields may contain spaces.
func fields(s string) ([]string, error) {
	var out []string
	for i := 0; i < len(s); {
		if s[i] == ' ' || s[i] == '\t' {
			i++
			continue
		}
		if s[i] == '"' {
			j := strings.IndexByte(s[i+1:], '"')
			if j < 0 {
				return nil, fmt.Errorf("unterminated quote")
			}
			out = append(out, s[i+1:i+1+j])
			i += j + 2
			continue
		}
		j := i
		for j < len(s) && s[j] != ' ' && s[j] != '\t' {
			j++
		}
		out = append(out, s[i:j])
		i = j
	}
	return out, nil
}

func parseLine(line string) (Camera, error) {
	f, err := fields(line)
	if err != nil {
		return Camera{}, err
	}
	if len(f) < 4 {
		return Camera{}, fmt.Errorf("need id type address label")
	}
	c := Camera{ID: f[0], Type: f[1], Address: f[2], Label: f[3], Options: map[string]string{}, Enabled: true}
	switch c.Type {
	case "tapo":
		c.Port = 554
	case "v380":
		c.Port = 8800
	}
	for _, o := range f[4:] {
		k, v, ok := strings.Cut(o, "=")
		if !ok || k == "" {
			return c, fmt.Errorf("bad option %q", o)
		}
		if !optionKeys[c.Type][k] {
			return c, fmt.Errorf("camera %q: unknown option %q for %s", c.ID, k, c.Type)
		}
		c.Options[k] = v
	}
	for _, k := range []string{"port", "probe"} {
		p, ok := c.Options[k]
		if !ok {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return c, fmt.Errorf("bad %s %q", k, p)
		}
		if k == "port" {
			c.Port = n
		} else {
			c.ProbePort = n
		}
		delete(c.Options, k)
	}
	if u, ok := c.Options["user"]; ok && u == "" {
		delete(c.Options, "user") // "user=" means the default
	}
	if err := Validate(c); err != nil {
		return c, fmt.Errorf("camera %q: %w", c.ID, err)
	}
	if c.ProbePort == 0 {
		c.ProbePort = c.Port
		if c.Type == "tapo" {
			c.ProbePort = 2020
		}
	}
	if c.Type == "tapo" && c.Options["quality"] == "" {
		c.Options["quality"] = "sd"
	}
	if c.Type == "v380" && c.Options["user"] == "" {
		c.Options["user"] = c.Options["device"]
	}
	return c, nil
}

// Validate holds the per-camera rules shared by the file parser and the
// settings API. It returns a *FieldError. Uniqueness of ids is the caller's.
func Validate(c Camera) error {
	bad := func(field, msg string) error { return &FieldError{Field: field, Msg: msg} }
	if !idRe.MatchString(c.ID) {
		return bad("id", "bad id: use a-z, 0-9 and -, up to 32 characters, starting with a letter or digit")
	}
	if c.Type != "tapo" && c.Type != "v380" {
		return bad("type", "unknown type (want tapo or v380)")
	}
	if a, err := netip.ParseAddr(c.Address); err != nil || !a.Is4() {
		return bad("address", "address is not IPv4")
	}
	if n := utf8.RuneCountInString(c.Label); n < 1 || n > 40 {
		return bad("label", "label must be 1 to 40 characters")
	}
	if strings.ContainsRune(c.Label, '"') || strings.IndexFunc(c.Label, unicode.IsControl) >= 0 {
		return bad("label", "label must not contain a double quote or control characters")
	}
	for _, p := range []struct {
		name string
		n    int
	}{{"port", c.Port}, {"probe", c.ProbePort}} {
		if p.n < 0 || p.n > 65535 {
			return bad(p.name, "bad "+p.name)
		}
	}
	o := c.Options
	if q, ok := o["quality"]; ok {
		if c.Type != "tapo" {
			return bad("quality", "quality= is for tapo cameras only")
		}
		if q != "sd" && q != "hd" {
			return bad("quality", "bad quality (want sd or hd)")
		}
	}
	if _, ok := o["lens"]; ok {
		if c.Type != "v380" {
			return bad("lens", "lens= is for v380 cameras only")
		}
		if l := o["lens"]; l != "top" && l != "bottom" && l != "both" {
			return bad("lens", "bad lens (want top, bottom or both)")
		}
	}
	if c.Type == "v380" {
		if !digitsRe.MatchString(o["device"]) {
			return bad("device", "v380 needs numeric device=")
		}
	} else if _, ok := o["device"]; ok {
		return bad("device", "device= is for v380 cameras only")
	}
	if u, ok := o["user"]; ok && (u == "" || strings.ContainsAny(u, "\r\n")) {
		return bad("user", "bad user")
	}
	return nil
}

// Lens is the v380 lens option: top, bottom or both (the default).
func (c Camera) Lens() string {
	if l := c.Options["lens"]; l != "" {
		return l
	}
	return "both"
}

// Enabled returns the cameras that are switched on.
func Enabled(cams []Camera) []Camera {
	var out []Camera
	for _, c := range cams {
		if c.Enabled {
			out = append(out, c)
		}
	}
	return out
}

const offPrefix = "#off "

var headerLines = []string{
	"# Cameras for cctv-viewer. Managed by the Settings page: edits made there rewrite this file.",
	"# Format: id type address \"label\" [options]. See cameras.example.conf. A line starting #off is a disabled camera.",
}

// Format writes the camera list as the Settings page saves it: the fixed
// header, then one line per camera in order, defaults left out.
func Format(cams []Camera) []byte {
	var b bytes.Buffer
	for _, h := range headerLines {
		b.WriteString(h + "\n")
	}
	for _, c := range cams {
		if !c.Enabled {
			b.WriteString(offPrefix)
		}
		fmt.Fprintf(&b, "%s %s %s \"%s\"", c.ID, c.Type, c.Address, c.Label) // no escaping: fields() has none, and Validate bans "
		opts := map[string]string{}
		for k, v := range c.Options {
			opts[k] = v
		}
		defPort := 554
		if c.Type == "v380" {
			defPort = 8800
		}
		if c.Port != 0 && c.Port != defPort {
			opts["port"] = strconv.Itoa(c.Port)
		}
		defProbe := c.Port
		if defProbe == 0 {
			defProbe = defPort
		}
		if c.Type == "tapo" {
			defProbe = 2020
		}
		if c.ProbePort != 0 && c.ProbePort != defProbe {
			opts["probe"] = strconv.Itoa(c.ProbePort)
		}
		if opts["quality"] == "sd" {
			delete(opts, "quality")
		}
		if opts["lens"] == "both" {
			delete(opts, "lens")
		}
		if opts["user"] == opts["device"] {
			delete(opts, "user")
		}
		keys := make([]string, 0, len(opts))
		for k := range opts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(" " + k + "=" + opts[k])
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// HasComments reports whether the file has any # line that is neither
// Format's header nor a #off camera: text a rewrite would lose.
func HasComments(data []byte) bool {
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "#") || strings.HasPrefix(l, offPrefix) {
			continue
		}
		known := false
		for _, h := range headerLines {
			if l == h {
				known = true
			}
		}
		if !known {
			return true
		}
	}
	return false
}

// Streams returns the camera's single stream, named after its id: one
// connection per camera, shared by every viewer, in the grid and full screen.
func (c Camera) Streams() []Stream {
	if c.Type == "v380" {
		return []Stream{{c.ID, c.ID, "h265"}}
	}
	return []Stream{{c.ID, c.ID, "h264"}}
}

func (c Camera) GridStream() string { return c.Streams()[0].Name }

func (c Camera) FullStream() string { return c.Streams()[0].Name }

func EnvPrefix(id string) string {
	return strings.ToUpper(strings.ReplaceAll(id, "-", "_"))
}
