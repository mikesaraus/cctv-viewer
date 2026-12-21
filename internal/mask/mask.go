// Package mask hides credentials in text before it is logged or shown.
package mask

import (
	"bytes"
	"io"
	"regexp"
	"sync"
)

var (
	urlCreds = regexp.MustCompile(`://[^/\s]*@`)
	passFlag = regexp.MustCompile(`(--password[=\s]+)\S+`)
)

// String masks "://user:pass@" as "://***@" and the value after "--password".
func String(s string) string {
	s = urlCreds.ReplaceAllString(s, "://***@")
	return passFlag.ReplaceAllString(s, "${1}***")
}

type writer struct {
	mu     sync.Mutex
	w      io.Writer
	onLine func(string)
	buf    []byte
}

// NewWriter returns a line-buffered writer: each complete line is masked,
// passed to onLine (if not nil) and written to w with a trailing newline.
// Close flushes a final unterminated line.
func NewWriter(w io.Writer, onLine func(string)) io.WriteCloser {
	return &writer{w: w, onLine: onLine}
}

// maxLine bounds the buffer: a longer unterminated line is flushed in parts.
// It is large because go2rtc's producer-failure line carries the V380
// decoder's stderr, and the producer watcher must see the line whole (its
// url field comes last).
const maxLine = 1 << 20

func (m *writer) Write(p []byte) (int, error) {
	m.mu.Lock()
	m.buf = append(m.buf, p...)
	var lines []string
	for {
		i := bytes.IndexByte(m.buf, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, String(string(m.buf[:i])))
		m.buf = m.buf[i+1:]
	}
	if len(m.buf) > maxLine {
		lines = append(lines, String(string(m.buf)))
		m.buf = nil
	}
	err := m.write(lines)
	m.mu.Unlock()
	m.notify(lines)
	return len(p), err
}

func (m *writer) Close() error {
	m.mu.Lock()
	var lines []string
	if len(m.buf) > 0 {
		lines = []string{String(string(m.buf))}
		m.buf = nil
	}
	err := m.write(lines)
	m.mu.Unlock()
	m.notify(lines)
	return err
}

// write must be called with the lock held; notify without it, so that an
// onLine callback may call back into the writer.
func (m *writer) write(lines []string) error {
	for _, l := range lines {
		if _, err := io.WriteString(m.w, l+"\n"); err != nil {
			return err
		}
	}
	return nil
}

func (m *writer) notify(lines []string) {
	if m.onLine == nil {
		return
	}
	for _, l := range lines {
		m.onLine(l)
	}
}
