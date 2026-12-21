package mask

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestMask(t *testing.T) {
	cases := map[string]string{
		"url=rtsp://admin:Pw123@192.168.20.189:554/stream1": "url=rtsp://***@192.168.20.189:554/stream1",
		"--password hunter2 --ip x":                         "--password *** --ip x",
		"rtsp://u:p@ss@host/x":                              "rtsp://***@host/x",
		"--password=hunter2 --ip x":                         "--password=*** --ip x",
		"plain text, no creds http://host/path":             "plain text, no creds http://host/path",
	}
	for in, want := range cases {
		if got := String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriterSplitsLines(t *testing.T) {
	var out bytes.Buffer
	var lines []string
	w := NewWriter(&out, func(s string) { lines = append(lines, s) })
	w.Write([]byte("a rtsp://u:p@h/x\nb"))
	w.Write([]byte("\n"))
	w.Close()
	if len(lines) != 2 || lines[0] != "a rtsp://***@h/x" || lines[1] != "b" {
		t.Fatalf("lines = %q", lines)
	}
	if out.String() != "a rtsp://***@h/x\nb\n" {
		t.Fatalf("out = %q", out.String())
	}
}

func TestWriterFlushesPartialOnClose(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, nil)
	w.Write([]byte("tail rtsp://u:p@h"))
	w.Close()
	if out.String() != "tail rtsp://***@h\n" {
		t.Fatalf("out = %q", out.String())
	}
}

func TestWriterFlushesLongLine(t *testing.T) {
	var out bytes.Buffer
	var lines []string
	w := NewWriter(&out, func(s string) { lines = append(lines, s) })
	w.Write([]byte(strings.Repeat("x", 1<<20+1)))
	if len(lines) != 1 || len(lines[0]) != 1<<20+1 {
		t.Fatalf("got %d lines", len(lines))
	}
}

func TestWriterKeepsLinesUpTo1MiBWhole(t *testing.T) {
	var lines []string
	w := NewWriter(io.Discard, func(s string) { lines = append(lines, s) })
	chunk := []byte(strings.Repeat("y", 4096))
	for range 1 << 20 / len(chunk) {
		w.Write(chunk)
	}
	if len(lines) != 0 {
		t.Fatalf("a 1 MiB line was split: %d parts before its newline", len(lines))
	}
	w.Write([]byte("\n"))
	if len(lines) != 1 || len(lines[0]) != 1<<20 {
		t.Fatalf("got %d lines", len(lines))
	}
}

func TestWriterCallbackMayReenter(t *testing.T) {
	var w io.WriteCloser
	done := make(chan struct{})
	w = NewWriter(io.Discard, func(s string) {
		if s == "a" {
			w.Write([]byte("b\n"))
		}
	})
	go func() { w.Write([]byte("a\n")); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock")
	}
}
