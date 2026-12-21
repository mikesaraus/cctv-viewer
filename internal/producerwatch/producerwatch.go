// Package producerwatch reads go2rtc's output for producer failures and ends
// the failed stream's viewers (ruling R24).
//
// When a running camera source fails (e.g. RTSP "i/o timeout"), go2rtc
// reconnects by itself, at once and then on a timer, for as long as any
// consumer stays attached, even when the camera answers 401/403. Those
// consumers get no error frame, so the gateway's login budget and guard never
// see the retries (docs/notes/go2rtc-facts.md §7). Dropping the stream's
// viewers takes go2rtc's consumers away, which stops its reconnect loop; the
// viewers come back through the hub, where each camera login is charged.
package producerwatch

import (
	"strconv"
	"strings"
	"sync"

	"cctv-viewer/internal/go2rtcconf"
	"cctv-viewer/internal/mask"
)

// FailedURL returns the source url of a go2rtc producer-failure line, e.g.
//
//	15:56:38.244 WRN github.com/AlexxIT/go2rtc/internal/streams/producer.go:255 > error="… i/o timeout" url=rtsp://***@192.168.20.189:554/stream2
//
// The line must name go2rtc's streams/producer.go as its caller (before
// " > "; not another package's producer.go) and end with a
// url field, bare or quoted (zerolog quotes values with spaces, such as an
// exec: source). Any other line gives ok=false.
func FailedURL(line string) (url string, ok bool) {
	head, _, found := strings.Cut(line, " > ")
	if !found || !strings.Contains(head, "streams/producer.go") {
		return "", false
	}
	// The url field comes last (zerolog's console writer sorts fields, and
	// the line has only error and url), so a " url=" inside the quoted error
	// text is never the last one.
	i := strings.LastIndex(line, " url=")
	if i < 0 {
		return "", false
	}
	v := line[i+len(" url="):]
	if strings.HasPrefix(v, `"`) {
		q, err := strconv.QuotedPrefix(v)
		if err != nil {
			return "", false // cut off
		}
		v, _ = strconv.Unquote(q)
	} else if j := strings.IndexAny(v, " \t"); j >= 0 {
		v = v[:j]
	}
	return v, v != ""
}

// Watcher drops a stream's viewers when go2rtc reports that its source failed.
type Watcher struct {
	drop func(stream string)
	logf func(format string, args ...any)

	mu      sync.Mutex
	streams map[string][]string // masked source -> streams using it
	unknown map[string]bool     // urls already reported as unknown
}

// New builds a Watcher for the streams go2rtc.yaml was generated with. Each
// source is keyed by its masked form, which is what go2rtc's output shows
// once the supervisor has masked it. drop ends a stream's viewers
// (hub.Drop); logf (nil: discard) gets one line per drop.
func New(sources []go2rtcconf.StreamSource, drop func(stream string), logf func(format string, args ...any)) *Watcher {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	w := &Watcher{drop: drop, logf: logf}
	w.SetSources(sources)
	return w
}

// SetSources replaces the sources the watcher knows, for a reloaded camera
// list. It is safe while OnLine runs.
func (w *Watcher) SetSources(sources []go2rtcconf.StreamSource) {
	m := map[string][]string{}
	for _, s := range sources {
		k := mask.String(s.Source)
		m[k] = append(m[k], s.Stream)
	}
	w.mu.Lock()
	w.streams = m
	w.unknown = map[string]bool{}
	w.mu.Unlock()
}

// Streams returns the streams whose source go2rtc prints as url.
func (w *Watcher) Streams(url string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.streams[mask.String(url)]
}

// OnLine handles one line of go2rtc's (masked) output; use it as the
// supervisor's OnLine. A producer failure of a known source drops that
// stream's viewers; an unknown source is logged once per url and ignored.
func (w *Watcher) OnLine(line string) {
	url, ok := FailedURL(line)
	if !ok {
		return
	}
	streams := w.Streams(url)
	if len(streams) == 0 {
		k := mask.String(url)
		w.mu.Lock()
		seen := w.unknown[k]
		w.unknown[k] = true
		w.mu.Unlock()
		if !seen {
			w.logf("go2rtc: source failed but matches no stream, ignored: %s", k)
		}
		return
	}
	for _, s := range streams {
		w.drop(s)
		w.logf("stream %s: camera stream failed, viewers dropped so reconnects go through the login budget", s)
	}
}
