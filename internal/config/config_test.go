package config

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const example = `# id  type  address  label  options
tc70      tapo  192.168.20.189  "TC70"
v380-152  v380  192.168.20.152  "V380 12345678"  device=12345678
`

func TestParseExample(t *testing.T) {
	cams, err := Parse(strings.NewReader(example))
	if err != nil {
		t.Fatal(err)
	}
	if len(cams) != 2 {
		t.Fatalf("got %d cameras", len(cams))
	}
	tc, v := cams[0], cams[1]
	if tc.Port != 554 || v.Port != 8800 {
		t.Errorf("ports %d %d", tc.Port, v.Port)
	}
	if v.Options["device"] != "12345678" {
		t.Errorf("device %q", v.Options["device"])
	}
	if tc.Label != "TC70" || v.Label != "V380 12345678" {
		t.Errorf("labels %q %q", tc.Label, v.Label)
	}
	if v.Options["user"] != "12345678" {
		t.Errorf("user default %q", v.Options["user"])
	}
}

func TestPortOverride(t *testing.T) {
	cams, err := Parse(strings.NewReader(`a tapo 127.0.0.1 "A" port=18554`))
	if err != nil || cams[0].Port != 18554 {
		t.Fatalf("%v %+v", err, cams)
	}
}

func TestProbePort(t *testing.T) {
	cams, err := Parse(strings.NewReader(example + `a tapo 127.0.0.1 "A" port=18554 probe=18554
b v380 127.0.0.1 "B" device=1 port=1
`))
	if err != nil {
		t.Fatal(err)
	}
	// Tapo: never the RTSP port (logins lock after repeated connections).
	for i, want := range []int{2020, 8800, 18554, 1} {
		if cams[i].ProbePort != want {
			t.Errorf("%s: ProbePort %d, want %d", cams[i].ID, cams[i].ProbePort, want)
		}
	}
	if _, ok := cams[2].Options["probe"]; ok {
		t.Error("probe= left in Options")
	}
}

func TestStreams(t *testing.T) {
	cams, _ := Parse(strings.NewReader(example))
	tc, v := cams[0], cams[1]
	ss := tc.Streams()
	if len(ss) != 1 || ss[0] != (Stream{"tc70", "tc70", "h264"}) {
		t.Errorf("tapo streams %+v", ss)
	}
	if tc.GridStream() != "tc70" || tc.FullStream() != "tc70" {
		t.Error("tapo grid/full")
	}
	vs := v.Streams()
	if len(vs) != 1 || vs[0].Name != "v380-152" || vs[0].Codec != "h265" {
		t.Errorf("v380 streams %+v", vs)
	}
	if v.GridStream() != "v380-152" || v.FullStream() != "v380-152" {
		t.Error("v380 grid/full")
	}
}

func TestQuality(t *testing.T) {
	cams, err := Parse(strings.NewReader(example + "hd1 tapo 192.168.20.50 \"HD\" quality=hd\n"))
	if err != nil {
		t.Fatal(err)
	}
	if q := cams[0].Options["quality"]; q != "sd" {
		t.Errorf("default quality %q, want sd", q)
	}
	if q := cams[2].Options["quality"]; q != "hd" {
		t.Errorf("quality %q, want hd", q)
	}
	if _, ok := cams[1].Options["quality"]; ok {
		t.Error("v380 has a quality")
	}
	if len(cams[2].Streams()) != 1 || cams[2].FullStream() != "hd1" {
		t.Errorf("hd streams %+v", cams[2].Streams())
	}
}

func TestQualityErrorNamesCameraAndOption(t *testing.T) {
	_, err := Parse(strings.NewReader("# c\nx1 tapo 1.2.3.4 \"A\" quality=ultra"))
	if err == nil || !strings.Contains(err.Error(), "x1") || !strings.Contains(err.Error(), "quality") {
		t.Errorf("err %v", err)
	}
}

func TestUnknownOptionNamesCameraAndKey(t *testing.T) {
	_, err := Parse(strings.NewReader("# c\nx1 tapo 1.2.3.4 \"A\" qualty=hd"))
	if err == nil || !strings.Contains(err.Error(), "x1") || !strings.Contains(err.Error(), "qualty") {
		t.Errorf("err %v", err)
	}
}

func TestShippedConfigsParse(t *testing.T) {
	for _, f := range []string{"../../cameras.example.conf", "../../cameras.dev.conf"} {
		if _, err := Load(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestExampleConfigShowsOffAndLens(t *testing.T) {
	cams, err := Load("../../cameras.example.conf")
	if err != nil {
		t.Fatal(err)
	}
	var off, lens bool
	for _, c := range cams {
		if !c.Enabled && c.Type == "tapo" {
			off = true
		}
		if c.Type == "v380" && c.Enabled && c.Lens() == "top" {
			lens = true
		}
	}
	if !off || !lens {
		t.Errorf("example lacks a #off tapo (%v) or a v380 lens=top (%v)", off, lens)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"dup":        "a tapo 1.2.3.4 \"A\"\na tapo 1.2.3.5 \"B\"",
		"upper":      "TC70 tapo 1.2.3.4 \"A\"",
		"underscore": "a_b tapo 1.2.3.4 \"A\"",
		"type":       "a foo 1.2.3.4 \"A\"",
		"addr":       "a tapo cam.local \"A\"",
		"addr6":      "a tapo 1.2.3 \"A\"",
		"nodevice":   "a v380 1.2.3.4 \"A\"",
		"baddevice":  "a v380 1.2.3.4 \"A\" device=12x",
		"port":       "a tapo 1.2.3.4 \"A\" port=abc",
		"port0":      "a tapo 1.2.3.4 \"A\" port=70000",
		"probe":      "a tapo 1.2.3.4 \"A\" probe=x",
		"probe0":     "a tapo 1.2.3.4 \"A\" probe=0",
		"quality":    "a tapo 1.2.3.4 \"A\" quality=ultra",
		"qualityv":   "a v380 1.2.3.4 \"A\" device=1 quality=sd",
		"typo":       "a tapo 1.2.3.4 \"A\" qualty=hd",
		"tapodevice": "a tapo 1.2.3.4 \"A\" device=1",
		"v380extra":  "a v380 1.2.3.4 \"A\" device=1 colour=red",
		"probebig":   "a v380 1.2.3.4 \"A\" device=1 probe=65536",
	}
	for name, in := range cases {
		_, err := Parse(strings.NewReader("# c\n" + in))
		if err == nil {
			t.Errorf("%s: want error", name)
			continue
		}
		want := "line 2"
		if name == "dup" {
			want = "line 3"
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %q lacks %q", name, err, want)
		}
	}
}

func TestEnvPrefix(t *testing.T) {
	if EnvPrefix("tc70") != "TC70" || EnvPrefix("v380-152") != "V380_152" {
		t.Error("prefix")
	}
}

func TestParseOffLine(t *testing.T) {
	cams, err := Parse(strings.NewReader("# comment\n#off tapo-a tapo 192.168.20.1 \"A\"\nb tapo 192.168.20.2 \"B\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cams) != 2 || cams[0].ID != "tapo-a" || cams[0].Enabled || cams[1].ID != "b" || !cams[1].Enabled {
		t.Fatalf("cams = %+v", cams)
	}
	if got := Enabled(cams); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("Enabled = %+v", got)
	}
	if _, err := Parse(strings.NewReader("#off a tapo 1.2.3.4 \"A\"\nb tapo 1.2.3.5 \"B\"\n#off b tapo 1.2.3.6 \"C\"\n")); err == nil {
		t.Error("duplicate id across enabled and disabled accepted")
	}
}

func TestLens(t *testing.T) {
	cams, err := Parse(strings.NewReader("a v380 1.2.3.4 \"A\" device=1\nb v380 1.2.3.5 \"B\" device=2 lens=top\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cams[0].Lens() != "both" || cams[1].Lens() != "top" {
		t.Errorf("lens %q %q", cams[0].Lens(), cams[1].Lens())
	}
	if _, err := Parse(strings.NewReader("a v380 1.2.3.4 \"A\" device=1 lens=left\n")); err == nil {
		t.Error("bad lens accepted")
	}
	if _, err := Parse(strings.NewReader("a tapo 1.2.3.4 \"A\" lens=top\n")); err == nil {
		t.Error("lens on tapo accepted")
	}
}

func TestFormatRoundTrip(t *testing.T) {
	in := "a tapo 192.168.20.1 \"Front door é\" quality=hd\n" +
		"#off b tapo 192.168.20.2 \"B\" port=8554 probe=2021\n" +
		"c v380 192.168.20.3 \"Back yard\" device=123 lens=bottom user=bob\n" +
		"#off d v380 192.168.20.4 \"D\" device=9 probe=1234\n" +
		"e tapo 192.168.20.5 \"E\"\n" +
		"f tapo 192.168.20.6 \"a\\b\"\n" +
		"g tapo 192.168.20.7 \"x\u00a0y\u200bz\"\n"
	cams, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	out := Format(cams)
	back, err := Parse(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !reflect.DeepEqual(cams, back) {
		t.Errorf("round trip differs:\n%+v\n%+v\n%s", cams, back, out)
	}
	if HasComments(out) {
		t.Error("formatted output has comments")
	}
}

func TestFormatOmitsDefaults(t *testing.T) {
	cams, _ := Parse(strings.NewReader("a tapo 1.2.3.4 \"A\" quality=sd port=554 probe=2020\nb v380 1.2.3.5 \"B\" device=7 user=7 lens=both port=8800 probe=8800\n#off c tapo 1.2.3.6 \"C\"\n"))
	out := string(Format(cams))
	for _, bad := range []string{"quality=", "port=", "probe=", "lens=", "user="} {
		if strings.Contains(out, bad) {
			t.Errorf("default %s written:\n%s", bad, out)
		}
	}
	for _, want := range []string{"a tapo 1.2.3.4 \"A\"\n", "b v380 1.2.3.5 \"B\" device=7\n", "#off c tapo 1.2.3.6 \"C\"\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "cameras.example.conf") || !strings.HasPrefix(out, "#") {
		t.Errorf("header missing:\n%s", out)
	}
	if got := Format(nil); HasComments(got) || !bytes.Contains(got, []byte("cameras.example.conf")) {
		t.Errorf("Format(nil) = %q", got)
	}
	_, err := Parse(bytes.NewReader(Format(nil)))
	if err != nil {
		t.Error(err)
	}
	// options sorted
	c := Camera{ID: "x", Type: "tapo", Address: "1.2.3.4", Label: "X", Enabled: true, Port: 8554, ProbePort: 2021, Options: map[string]string{"quality": "hd"}}
	if !strings.Contains(string(Format([]Camera{c})), "\"X\" port=8554 probe=2021 quality=hd\n") {
		t.Errorf("order: %s", Format([]Camera{c}))
	}
}

func TestValidateFields(t *testing.T) {
	tapo := func(mod func(*Camera)) Camera {
		c := Camera{ID: "a", Type: "tapo", Address: "192.168.0.1", Label: "A", Enabled: true, Options: map[string]string{"quality": "sd"}}
		mod(&c)
		return c
	}
	v380 := func(mod func(*Camera)) Camera {
		c := Camera{ID: "a", Type: "v380", Address: "192.168.0.1", Label: "A", Enabled: true, Options: map[string]string{"device": "123"}}
		mod(&c)
		return c
	}
	cases := []struct {
		name  string
		c     Camera
		field string
	}{
		{"ok tapo", tapo(func(*Camera) {}), ""},
		{"ok v380", v380(func(*Camera) {}), ""},
		{"ok lens", v380(func(c *Camera) { c.Options["lens"] = "top" }), ""},
		{"id upper", tapo(func(c *Camera) { c.ID = "A" }), "id"},
		{"id empty", tapo(func(c *Camera) { c.ID = "" }), "id"},
		{"id dash first", tapo(func(c *Camera) { c.ID = "-a" }), "id"},
		{"id long", tapo(func(c *Camera) { c.ID = strings.Repeat("a", 33) }), "id"},
		{"type", tapo(func(c *Camera) { c.Type = "foo" }), "type"},
		{"addr name", tapo(func(c *Camera) { c.Address = "cam.local" }), "address"},
		{"addr v6", tapo(func(c *Camera) { c.Address = "::1" }), "address"},
		{"label empty", tapo(func(c *Camera) { c.Label = "" }), "label"},
		{"label long", tapo(func(c *Camera) { c.Label = strings.Repeat("é", 41) }), "label"},
		{"label 40 runes", tapo(func(c *Camera) { c.Label = strings.Repeat("é", 40) }), ""},
		{"label quote", tapo(func(c *Camera) { c.Label = `a"b` }), "label"},
		{"label ctrl", tapo(func(c *Camera) { c.Label = "a\nb" }), "label"},
		{"quality", tapo(func(c *Camera) { c.Options["quality"] = "ultra" }), "quality"},
		{"quality on v380", v380(func(c *Camera) { c.Options["quality"] = "sd" }), "quality"},
		{"device missing", v380(func(c *Camera) { delete(c.Options, "device") }), "device"},
		{"device letters", v380(func(c *Camera) { c.Options["device"] = "12x" }), "device"},
		{"device on tapo", tapo(func(c *Camera) { c.Options["device"] = "1" }), "device"},
		{"lens", v380(func(c *Camera) { c.Options["lens"] = "left" }), "lens"},
		{"lens on tapo", tapo(func(c *Camera) { c.Options["lens"] = "top" }), "lens"},
		{"user newline", v380(func(c *Camera) { c.Options["user"] = "a\nb" }), "user"},
		{"user empty", v380(func(c *Camera) { c.Options["user"] = "" }), "user"},
	}
	for _, tc := range cases {
		err := Validate(tc.c)
		if tc.field == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: err %v, want field %s", tc.name, err, tc.field)
		} else if fe.Error() != fe.Msg || fe.Msg == "" {
			t.Errorf("%s: Error() %q Msg %q", tc.name, fe.Error(), fe.Msg)
		}
	}
}

func TestHasComments(t *testing.T) {
	cams, _ := Parse(strings.NewReader("a tapo 1.2.3.4 \"A\"\n#off b tapo 1.2.3.5 \"B\"\n"))
	out := Format(cams)
	if HasComments(out) {
		t.Error("own output reported as having comments")
	}
	if !HasComments(append(out, []byte("# my note\n")...)) {
		t.Error("note not detected")
	}
	if HasComments([]byte("\n\n")) || HasComments(nil) {
		t.Error("empty reported")
	}
	if !HasComments([]byte("#offer\n")) {
		t.Error("#offer is a comment, not #off")
	}
}
