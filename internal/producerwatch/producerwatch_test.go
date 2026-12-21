package producerwatch

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"cctv-viewer/internal/config"
	"cctv-viewer/internal/go2rtcconf"
	"cctv-viewer/internal/mask"
)

// tapoLine is verbatim from the real TC70 (2026-12-20), as the supervisor
// passes it on (masked).
const tapoLine = `15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="read tcp 192.168.0.10:58069->192.168.20.189:554: i/o timeout" url=rtsp://***@192.168.20.189:554/stream2`

// v380Line has the real V380 line's shape (zerolog quotes a value with
// spaces; the decoder's stderr is escaped into the error), with the paths of
// the go2rtcconf example options.
const v380Line = `15:46:07.061 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="exec/pipe: read |0: i/o timeout\npe=0x18 len=279\n[FRAME] unknown type=0x18 len=279" url="exec:/x/cctv-viewer v380-run --id 12345678 --user 12345678 --ip 192.168.20.152 --port 8800 --pass-env V380_152_PASS --decoder /x/V380Decoder#killsignal=15#killtimeout=5#timeout=20s"`

const v380URL = "exec:/x/cctv-viewer v380-run --id 12345678 --user 12345678 --ip 192.168.20.152 --port 8800 --pass-env V380_152_PASS --decoder /x/V380Decoder#killsignal=15#killtimeout=5#timeout=20s"

func TestFailedURL(t *testing.T) {
	for _, tc := range []struct{ name, line, want string }{
		{"tapo", tapoLine, "rtsp://***@192.168.20.189:554/stream2"},
		{"v380", v380Line, v380URL},
		{"path with @", `15:46:07.061 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="exec/pipe: EOF" url="exec:/Users/Shared/@Dev/x/cctv-viewer v380-run --id 1#killsignal=15#killtimeout=5#timeout=20s"`,
			"exec:/Users/Shared/@Dev/x/cctv-viewer v380-run --id 1#killsignal=15#killtimeout=5#timeout=20s"},
		{"url= inside the error", `15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="bad url=rtsp://***@10.0.0.1/x here" url=rtsp://***@192.168.20.189:554/stream2`,
			"rtsp://***@192.168.20.189:554/stream2"},
		{"other line number", `16:00:00.000 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:260 > error="EOF" url=rtsp://***@192.168.20.189:554/stream1`,
			"rtsp://***@192.168.20.189:554/stream1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FailedURL(tc.line)
			if !ok || got != tc.want {
				t.Errorf("FailedURL = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}
}

func TestFailedURLIgnoresOtherLines(t *testing.T) {
	for _, line := range []string{
		// docs/notes/go2rtc-facts.md
		`13:12:38.441 DBG [mp4] add consumer error="streams: wrong user/pass"`,
		`13:13:12.834 ERR github.com/AlexxIT/go2rtc/internal/mp4/mp4.go:130 > error="streams: wrong response on DESCRIBE"`,
		`13:08:24.468 ERR github.com/AlexxIT/go2rtc/internal/api/ws/ws.go:104 > host=127.0.0.1:1984 origin=http://192.168.0.10:8090 error="websocket: origin not allowed"`,
		`15:30:00.000 INF go2rtc platform=darwin/arm64 revision=085d6ab version=1.11.0`,
		`15:30:00.001 INF [api] listen addr=127.0.0.1:1984`,
		// a url field from another source file
		`15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/rtsp/rtsp.go:100 > error="EOF" url=rtsp://***@192.168.20.189:554/stream2`,
		// producer.go named only inside a value
		`15:56:38.244 ERR github.com/AlexxIT/go2rtc/internal/mp4/mp4.go:130 > error="see producer.go" url=rtsp://***@192.168.20.189:554/stream2`,
		// a producer.go outside go2rtc's streams package
		`15:56:38.244 WRN github.com/AlexxIT/go2rtc/pkg/core/producer.go:42 > error="EOF" url=rtsp://***@192.168.20.189:554/stream2`,
		`15:56:38.244 WRN github.com/AlexxIT/go2rtc/pkg/tapo/producer.go:42 > error="EOF" url=rtsp://***@192.168.20.189:554/stream2`,
		// producer.go without a url field
		`15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="EOF"`,
		`15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="EOF" url=`,
		// a cut-off quoted url
		`15:46:07.061 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="EOF" url="exec:/x/cctv-viewer v380-run`,
		`supervisor: /x/go2rtc exited (exit status 1); restarting in 5s`,
		``,
	} {
		if got, ok := FailedURL(line); ok {
			t.Errorf("FailedURL(%q) = %q, want no match", line, got)
		}
	}
}

func exampleSources(t *testing.T) []go2rtcconf.StreamSource {
	t.Helper()
	cams, err := config.Parse(strings.NewReader("tc70 tapo 192.168.20.189 TC70\nv380-152 v380 192.168.20.152 V380 device=12345678\n"))
	if err != nil {
		t.Fatal(err)
	}
	srcs, err := go2rtcconf.Sources(cams, go2rtcconf.Options{SelfBin: "/x/cctv-viewer", DecoderBin: "/x/V380Decoder"})
	if err != nil {
		t.Fatal(err)
	}
	return srcs
}

func TestStreamsMatchMaskedSources(t *testing.T) {
	w := New(exampleSources(t), func(string) {}, nil)
	for line, want := range map[string]string{tapoLine: "tc70", v380Line: "v380-152"} {
		u, ok := FailedURL(line)
		if !ok {
			t.Fatalf("no url in %q", line)
		}
		if got := w.Streams(u); !slices.Equal(got, []string{want}) {
			t.Errorf("Streams(%q) = %q, want [%s]", u, got, want)
		}
	}
	if got := w.Streams("rtsp://***@192.168.20.189:554/stream1"); got != nil {
		t.Errorf("another path matched %q", got)
	}
}

type recorder struct {
	mu    sync.Mutex
	drops []string
	logs  []string
}

func (r *recorder) drop(s string) { r.mu.Lock(); r.drops = append(r.drops, s); r.mu.Unlock() }
func (r *recorder) logf(f string, a ...any) {
	r.mu.Lock()
	r.logs = append(r.logs, fmt.Sprintf(f, a...))
	r.mu.Unlock()
}

func TestOnLineDropsTheFailedStream(t *testing.T) {
	r := &recorder{}
	w := New(exampleSources(t), r.drop, r.logf)
	w.OnLine(tapoLine)
	if !slices.Equal(r.drops, []string{"tc70"}) {
		t.Fatalf("drops = %q", r.drops)
	}
	want := "stream tc70: camera stream failed, viewers dropped so reconnects go through the login budget"
	if !slices.Equal(r.logs, []string{want}) {
		t.Fatalf("logs = %q", r.logs)
	}
	w.OnLine(v380Line)
	w.OnLine(tapoLine) // every failure drops again
	if !slices.Equal(r.drops, []string{"tc70", "v380-152", "tc70"}) {
		t.Fatalf("drops = %q", r.drops)
	}
}

// Review fix 12b: a V380 failure line carries the decoder's stderr, so it
// can be long. Fed through the supervisor's masking writer in pipe-sized
// chunks, a 200 KiB line must still reach OnLine whole and drop the stream.
func TestLongLineThroughMaskWriterDropsTheStream(t *testing.T) {
	r := &recorder{}
	w := New(exampleSources(t), r.drop, r.logf)
	out := mask.NewWriter(io.Discard, w.OnLine)
	stderr := strings.Repeat(`[FRAME] unknown type=0x18 len=279\n`, 200<<10/34)
	line := strings.Replace(v380Line, `error="`, `error="`+stderr, 1) + "\n"
	if len(line) < 200<<10 {
		t.Fatalf("line is %d bytes, want 200 KiB", len(line))
	}
	for b := []byte(line); len(b) > 0; {
		n := min(4096, len(b))
		if _, err := out.Write(b[:n]); err != nil {
			t.Fatal(err)
		}
		b = b[n:]
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.drops, []string{"v380-152"}) {
		t.Fatalf("drops = %q, want v380-152", r.drops)
	}
}

func TestOnLineIgnoresOtherLines(t *testing.T) {
	r := &recorder{}
	w := New(exampleSources(t), r.drop, r.logf)
	w.OnLine(`13:13:12.834 ERR github.com/AlexxIT/go2rtc/internal/mp4/mp4.go:130 > error="streams: wrong response on DESCRIBE"`)
	w.OnLine(`15:30:00.000 INF go2rtc platform=darwin/arm64 revision=085d6ab version=1.11.0`)
	if len(r.drops) != 0 || len(r.logs) != 0 {
		t.Fatalf("drops %q logs %q", r.drops, r.logs)
	}
}

func TestOnLineUnknownURLLoggedOncePerURL(t *testing.T) {
	r := &recorder{}
	w := New(exampleSources(t), r.drop, r.logf)
	a := `15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="EOF" url=rtsp://***@10.0.0.9:554/stream2`
	b := `15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="EOF" url=rtsp://***@10.0.0.9:554/stream1`
	w.OnLine(a)
	w.OnLine(a)
	w.OnLine(b)
	w.OnLine(a)
	if len(r.drops) != 0 {
		t.Fatalf("drops = %q", r.drops)
	}
	if len(r.logs) != 2 || !strings.Contains(r.logs[0], "rtsp://***@10.0.0.9:554/stream2") || !strings.Contains(r.logs[1], "rtsp://***@10.0.0.9:554/stream1") {
		t.Fatalf("logs = %q", r.logs)
	}
}

func TestOnLineMasksWhatItLogs(t *testing.T) {
	r := &recorder{}
	w := New(exampleSources(t), r.drop, r.logf)
	// OnLine gets masked lines; a raw one must still not leak through our log.
	w.OnLine(`15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="EOF" url=rtsp://fakeuser:fakepass@10.0.0.9:554/stream2`)
	if len(r.logs) != 1 || strings.Contains(r.logs[0], "fakepass") {
		t.Fatalf("logs = %q", r.logs)
	}
}

func TestWatcherSetSources(t *testing.T) {
	r := &recorder{}
	w := New(nil, r.drop, r.logf)
	w.OnLine(tapoLine)
	if len(r.drops) != 0 {
		t.Fatalf("drops before SetSources = %q", r.drops)
	}
	w.SetSources(exampleSources(t))
	w.OnLine(tapoLine)
	if !slices.Equal(r.drops, []string{"tc70"}) {
		t.Fatalf("drops after SetSources = %q", r.drops)
	}
}

func TestWatcherSetSourcesRace(t *testing.T) {
	r := &recorder{}
	srcs := exampleSources(t)
	w := New(srcs, r.drop, r.logf)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 200 {
			w.OnLine(tapoLine)
		}
	}()
	go func() {
		defer wg.Done()
		for range 200 {
			w.SetSources(srcs)
		}
	}()
	wg.Wait()
}
