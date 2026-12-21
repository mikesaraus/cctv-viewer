// Package go2rtcconf generates go2rtc.yaml from the camera list.
//
// Credentials never appear in the output: Tapo URLs carry ${<PREFIX>_USER}
// and ${<PREFIX>_PASS}, which go2rtc expands from its environment, and the
// V380 wrapper is told only the name of the env var holding the password.
package go2rtcconf

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"cctv-viewer/internal/config"
)

type Options struct {
	APIListen  string // go2rtc HTTP API, e.g. 127.0.0.1:1984
	RTSPListen string // go2rtc RTSP server, e.g. 127.0.0.1:8554; "" turns it off
	SelfBin    string // path of the cctv-viewer binary (runs v380-run)
	DecoderBin string // path of V380Decoder
	// ExecTrace sets go2rtc's exec log to trace, the only level at which
	// go2rtc v1.11.0 prints an exec source's stderr (the V380 decoder's own
	// lines). Exec sources here never print a password.
	ExecTrace bool
	// StateDir (optional) is where v380-run keeps each V380's disconnect
	// time; the camera then rests Rest after a disconnect, whoever asks for
	// the next login (go2rtc's own reconnect included).
	StateDir string
	Rest     time.Duration
}

// exec: sources are split on spaces and '#' starts go2rtc's source
// parameters, so exec arguments containing either would be cut short silently.
const badPathChars = " \t#"

// StreamSource is one go2rtc stream and its source, as written to go2rtc.yaml.
type StreamSource struct{ Stream, Source string }

// Sources returns the streams Generate writes, in config order, with their
// sources. Tapo sources carry the ${…} placeholders, not credentials.
func Sources(cams []config.Camera, o Options) ([]StreamSource, error) {
	for name, p := range map[string]string{"SelfBin": o.SelfBin, "DecoderBin": o.DecoderBin, "StateDir": o.StateDir} {
		if strings.ContainsAny(p, badPathChars) {
			return nil, fmt.Errorf("%s %q contains a space or '#'", name, p)
		}
	}
	var out []StreamSource
	for _, c := range cams {
		for _, s := range c.Streams() {
			src, err := source(c, o)
			if err != nil {
				return nil, err
			}
			out = append(out, StreamSource{Stream: s.Name, Source: src})
		}
	}
	return out, nil
}

// Generate returns go2rtc.yaml for cams. Output is deterministic, with the
// streams sorted by name whatever the camera order.
func Generate(cams []config.Camera, o Options) ([]byte, error) {
	srcs, err := Sources(cams, o)
	if err != nil {
		return nil, err
	}
	return Render(srcs, o)
}

// Render returns go2rtc.yaml for streams already built by Sources (with the
// same Options), so a caller can use one source list for the file and for
// anything else that must match it.
//
// WebRTC is off (ruling R19: the player is MSE only): an empty webrtc.listen
// replaces go2rtc's default ":8555", and go2rtc v1.11.0 then opens no WebRTC
// listener. The gateway also lets no WebRTC request through (wsproxy).
func Render(srcs []StreamSource, o Options) ([]byte, error) {
	// Sorted by stream name: the camera order is the page's business, and
	// a config that changed with it would restart go2rtc on every rearrange.
	srcs = slices.SortedFunc(slices.Values(srcs), func(a, b StreamSource) int { return strings.Compare(a.Stream, b.Stream) })
	streams := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range srcs {
		streams.Content = append(streams.Content,
			str(s.Stream),
			&yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{str(s.Source)}})
	}
	kv := []any{
		"api", mapping("listen", str(o.APIListen)),
		"rtsp", mapping("listen", str(o.RTSPListen)),
		"webrtc", mapping("listen", str("")),
	}
	if o.ExecTrace {
		kv = append(kv, "log", mapping("exec", str("trace")))
	}
	doc := mapping(append(kv, "streams", streams)...)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func source(c config.Camera, o Options) (string, error) {
	p := config.EnvPrefix(c.ID)
	switch c.Type {
	case "tapo":
		path := "stream2"
		if c.Options["quality"] == "hd" {
			path = "stream1"
		}
		return fmt.Sprintf("rtsp://${%s_USER}:${%s_PASS}@%s:%d/%s", p, p, c.Address, c.Port, path), nil
	case "v380":
		if strings.ContainsAny(c.Options["user"], badPathChars) {
			return "", fmt.Errorf("camera %q: user contains a space or '#'", c.ID)
		}
		// go2rtc sends SIGTERM to the wrapper when the last viewer leaves and
		// waits 5 s before killing it, so the decoder can log out cleanly.
		// timeout=20s: go2rtc's own limit for a pipe without data is 5 s, but
		// a V380 sometimes pauses for 4-8 s and then carries on (seen
		// 2026-12-21 with two V380s streaming). The decoder gives up after
		// 15 s without data, so it decides, not go2rtc.
		rest := ""
		if o.StateDir != "" {
			rest = fmt.Sprintf(" --state-dir %s --rest %s", o.StateDir, o.Rest)
		}
		return fmt.Sprintf("exec:%s v380-run --id %s --user %s --ip %s --port %d --pass-env %s_PASS --decoder %s%s#killsignal=15#killtimeout=5#timeout=20s",
			o.SelfBin, c.Options["device"], c.Options["user"], c.Address, c.Port, p, o.DecoderBin, rest), nil
	}
	return "", fmt.Errorf("camera %q: unknown type %q", c.ID, c.Type)
}

func str(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func mapping(kv ...any) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for i := 0; i < len(kv); i += 2 {
		n.Content = append(n.Content, str(kv[i].(string)), kv[i+1].(*yaml.Node))
	}
	return n
}
