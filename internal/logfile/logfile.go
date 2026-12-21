// Package logfile writes the gateway's log to a private file next to stderr,
// so what happened can be read back after the fact.
package logfile

import (
	"bytes"
	"io"
	"os"
	"sync"
)

// Open opens path for appending with mode 600, tightening an existing file.
// A file already over maxBytes is moved to path+".1" first (replacing the
// previous one), so the log keeps at most two files.
func Open(path string, maxBytes int64) (*os.File, error) {
	if st, err := os.Stat(path); err == nil && st.Size() > maxBytes {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

type locked struct {
	mu sync.Mutex
	w  io.Writer
}

// Locked serialises writes to w, so lines from several writers don't mix
// as long as each Write carries whole lines.
func Locked(w io.Writer) io.Writer { return &locked{w: w} }

func (l *locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

type prefix struct {
	mu   sync.Mutex
	w    io.Writer
	tag  []byte
	skip func(line []byte) bool
	part []byte
}

// Prefix puts tag before every line written to it and passes on only whole
// lines, one Write per line.
func Prefix(w io.Writer, tag string) io.Writer { return PrefixFilter(w, tag, nil) }

// PrefixFilter is Prefix that leaves out every line for which skip (if not
// nil) is true. skip sees the line without the tag, newline included.
func PrefixFilter(w io.Writer, tag string, skip func(line []byte) bool) io.Writer {
	return &prefix{w: w, tag: []byte(tag), skip: skip}
}

func (p *prefix) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(b)
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			p.part = append(p.part, b...)
			break
		}
		line := make([]byte, 0, len(p.tag)+len(p.part)+i+1)
		line = append(append(append(line, p.tag...), p.part...), b[:i+1]...)
		p.part = p.part[:0]
		b = b[i+1:]
		if p.skip != nil && p.skip(line[len(p.tag):]) {
			continue
		}
		if _, err := p.w.Write(line); err != nil {
			return n, err
		}
	}
	return n, nil
}
