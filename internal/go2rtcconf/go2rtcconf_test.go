package go2rtcconf

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"cctv-viewer/internal/config"
)

const example = `# id  type  address  label  options
tc70      tapo  192.168.20.189  "TC70"
v380-152  v380  192.168.20.152  "V380 12345678"  device=12345678
`

var exampleOpts = Options{
	APIListen:  "127.0.0.1:1984",
	RTSPListen: "127.0.0.1:8554",
	SelfBin:    "/x/cctv-viewer",
	DecoderBin: "/x/V380Decoder",
}

func exampleCams(t *testing.T) []config.Camera {
	t.Helper()
	cams, err := config.Parse(strings.NewReader(example))
	if err != nil {
		t.Fatal(err)
	}
	return cams
}

func TestGenerateGolden(t *testing.T) {
	got, err := Generate(exampleCams(t), exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/golden.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("Generate mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	cams := exampleCams(t)
	a, _ := Generate(cams, exampleOpts)
	for i := 0; i < 20; i++ {
		b, _ := Generate(cams, exampleOpts)
		if string(a) != string(b) {
			t.Fatal("output differs between runs")
		}
	}
}

func TestGenerateIgnoresCameraOrder(t *testing.T) {
	// The page order lives in cameras.conf; rearranging cameras must not
	// change go2rtc's config, or a drag on the page would restart go2rtc.
	cams := exampleCams(t)
	a, err := Generate(cams, exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	cams[0], cams[1] = cams[1], cams[0]
	b, err := Generate(cams, exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Errorf("config depends on camera order:\n%s\n---\n%s", a, b)
	}
	if strings.Index(string(a), "tc70:") > strings.Index(string(a), "v380-152:") {
		t.Errorf("streams not sorted by name:\n%s", a)
	}
}

var credAt = regexp.MustCompile(`\$\{[A-Z0-9_]+\}@`)

func TestGenerateHasNoLiteralSecrets(t *testing.T) {
	cams := exampleCams(t)
	cams[0].Options["user"] = "admin" // must never leak into the URL
	out, err := Generate(cams, exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	rest := credAt.ReplaceAllString(string(out), "")
	if strings.Contains(rest, "@") {
		t.Errorf("literal '@' outside ${…}@ forms:\n%s", out)
	}
	if strings.Contains(string(out), "admin") {
		t.Errorf("option value leaked into output:\n%s", out)
	}
}

func TestGenerateUnknownType(t *testing.T) {
	cams := []config.Camera{{ID: "x", Type: "foo", Address: "1.2.3.4", Port: 1}}
	if _, err := Generate(cams, exampleOpts); err == nil {
		t.Error("want error for unknown type")
	}
}

func TestGenerateRejectsPathsExecWouldSplit(t *testing.T) {
	for _, bad := range []string{"/My Apps/cctv-viewer", "/x/a#b"} {
		o := exampleOpts
		o.SelfBin = bad
		if _, err := Generate(exampleCams(t), o); err == nil {
			t.Errorf("SelfBin %q: want error", bad)
		}
		o = exampleOpts
		o.DecoderBin = bad
		if _, err := Generate(exampleCams(t), o); err == nil {
			t.Errorf("DecoderBin %q: want error", bad)
		}
	}
}

// go2rtc reads the file with yaml.v3 too: values must decode to what we meant.
func TestGenerateRoundTrips(t *testing.T) {
	out, err := Generate(exampleCams(t), exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		API    struct{ Listen string }
		RTSP   struct{ Listen string }
		WebRTC struct {
			Listen     string
			Candidates []string
		}
		Streams map[string][]string
	}
	// go2rtc v1.11.0 presets webrtc.listen to ":8555" before loading the
	// file, and listens only when it is not empty (internal/webrtc,
	// pkg/webrtc NewServerAPI). The player is MSE only (ruling R19).
	cfg.WebRTC.Listen = ":8555"
	if err := yaml.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.API.Listen != "127.0.0.1:1984" || cfg.RTSP.Listen != "127.0.0.1:8554" ||
		cfg.WebRTC.Listen != "" || len(cfg.WebRTC.Candidates) != 0 {
		t.Errorf("decoded %+v", cfg)
	}
	if len(cfg.Streams) != 2 || len(cfg.Streams["tc70"]) != 1 || len(cfg.Streams["tc70-hd"]) != 0 ||
		!strings.HasSuffix(cfg.Streams["v380-152"][0], "#killsignal=15#killtimeout=5#timeout=20s") {
		t.Errorf("streams %+v", cfg.Streams)
	}
}

func TestGenerateRejectsV380UserExecWouldSplit(t *testing.T) {
	cams := exampleCams(t)
	cams[1].Options["user"] = "a#b"
	if _, err := Generate(cams, exampleOpts); err == nil {
		t.Error("want error for v380 user containing '#'")
	}
}

func TestGenerateTapoQualityPicksTheRTSPPath(t *testing.T) {
	cams := exampleCams(t)
	sd, _ := Generate(cams, exampleOpts)
	cams[0].Options["quality"] = "hd"
	hd, err := Generate(cams, exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sd), "/stream2") || strings.Contains(string(sd), "/stream1") {
		t.Errorf("sd config:\n%s", sd)
	}
	if !strings.Contains(string(hd), "/stream1") || strings.Contains(string(hd), "/stream2") {
		t.Errorf("hd config:\n%s", hd)
	}
}

func TestSourcesAreTheGeneratedStreams(t *testing.T) {
	got, err := Sources(exampleCams(t), exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	want := []StreamSource{
		{Stream: "tc70", Source: "rtsp://${TC70_USER}:${TC70_PASS}@192.168.20.189:554/stream2"},
		{Stream: "v380-152", Source: "exec:/x/cctv-viewer v380-run --id 12345678 --user 12345678 --ip 192.168.20.152 --port 8800 --pass-env V380_152_PASS --decoder /x/V380Decoder#killsignal=15#killtimeout=5#timeout=20s"},
	}
	if len(got) != len(want) {
		t.Fatalf("Sources = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Sources[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	// the same checks as Generate
	cams := exampleCams(t)
	cams[1].Options["user"] = "a#b"
	if _, err := Sources(cams, exampleOpts); err == nil {
		t.Error("want error for v380 user containing '#'")
	}
}

func TestRenderOfSourcesIsGenerate(t *testing.T) {
	srcs, err := Sources(exampleCams(t), exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Render(srcs, exampleOpts)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := Generate(exampleCams(t), exampleOpts)
	if string(got) != string(want) {
		t.Errorf("Render(Sources) differs from Generate:\n%s\n---\n%s", got, want)
	}
}

// The V380 go2rtc logs exec at trace: go2rtc v1.11.0 prints an exec
// source's stderr (the decoder's own lines) only at that level.
func TestRenderExecTrace(t *testing.T) {
	o := Options{APIListen: "127.0.0.1:1985", SelfBin: "/x/self", DecoderBin: "/x/dec", ExecTrace: true}
	y, err := Render(nil, o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(y), "log:\n  exec: trace\n") {
		t.Errorf("no exec trace in:\n%s", y)
	}
	if !strings.Contains(string(y), "rtsp:\n  listen: \"\"\n") {
		t.Errorf("RTSP should be off with no RTSPListen:\n%s", y)
	}
	o.ExecTrace = false
	if y, _ := Render(nil, o); strings.Contains(string(y), "log:") {
		t.Errorf("log section without ExecTrace:\n%s", y)
	}
}

func TestV380SourceCarriesTheRest(t *testing.T) {
	o := exampleOpts
	o.StateDir, o.Rest = "/run/cctv", 30*time.Second
	got, err := Sources(exampleCams(t), o)
	if err != nil {
		t.Fatal(err)
	}
	want := "exec:/x/cctv-viewer v380-run --id 12345678 --user 12345678 --ip 192.168.20.152 --port 8800 --pass-env V380_152_PASS --decoder /x/V380Decoder --state-dir /run/cctv --rest 30s#killsignal=15#killtimeout=5#timeout=20s"
	if got[1].Source != want {
		t.Errorf("source\n%s\nwant\n%s", got[1].Source, want)
	}
	o.StateDir = "/run/my cctv"
	if _, err := Sources(exampleCams(t), o); err == nil {
		t.Error("want error for a state dir containing a space")
	}
}
