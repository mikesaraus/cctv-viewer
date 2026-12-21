package v380run

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestBeginFirstRunNeedsNoRest(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Unix(1000, 0)}
	s, err := Begin(dir, "12345678", 30*time.Second, c.now)
	if err != nil {
		t.Fatal(err)
	}
	defer s.End()
	st, err := os.Stat(filepath.Join(dir, "v380-12345678.state"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
}

func TestBeginRefusesWithinTheRest(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Unix(1000, 0)}
	s, err := Begin(dir, "1", 30*time.Second, c.now)
	if err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Minute) // the decoder ran a minute
	if err := s.End(); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(2 * time.Second)
	_, err = Begin(dir, "1", 30*time.Second, c.now)
	var re *RestError
	if !errors.As(err, &re) || re.Left != 28*time.Second {
		t.Fatalf("2 s after the end: err = %v, want a RestError with 28 s left", err)
	}
	c.t = c.t.Add(28 * time.Second)
	s, err = Begin(dir, "1", 30*time.Second, c.now)
	if err != nil {
		t.Fatalf("30 s after the end: %v", err)
	}
	s.End()
}

func TestBeginRefusesWhileAnotherRunHoldsTheCamera(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Unix(1000, 0)}
	s, err := Begin(dir, "1", 0, c.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Begin(dir, "1", 0, c.now); !errors.Is(err, ErrBusy) {
		t.Fatalf("second run: err = %v, want ErrBusy", err)
	}
	if other, err := Begin(dir, "2", 0, c.now); err != nil {
		t.Errorf("another camera: %v", err)
	} else {
		other.End()
	}
	s.End()
	if s, err = Begin(dir, "1", 0, c.now); err != nil {
		t.Fatalf("after End: %v", err)
	}
	s.End()
}

func TestBeginIgnoresAClockThatWentBack(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Unix(1000, 0)}
	s, _ := Begin(dir, "1", 30*time.Second, c.now)
	s.End()
	c.t = c.t.Add(-time.Hour)
	s, err := Begin(dir, "1", 30*time.Second, c.now)
	if err != nil {
		t.Fatalf("clock went back: %v (a stale end time must not block forever)", err)
	}
	s.End()
}

func TestBeginRejectsAnUnsafeDeviceID(t *testing.T) {
	for _, id := range []string{"", "../x", "a/b", "1 2"} {
		if _, err := Begin(t.TempDir(), id, 0, time.Now); err == nil {
			t.Errorf("device %q: no error", id)
		}
	}
}

func TestRestErrorSaysWhy(t *testing.T) {
	msg := (&RestError{Ago: 2 * time.Second, Left: 28 * time.Second}).Error()
	for _, frag := range []string{"2 s ago", "28 s", "not logging in"} {
		if !strings.Contains(msg, frag) {
			t.Errorf("message %q lacks %q", msg, frag)
		}
	}
	// The guard blocks a camera for 10 min on these: a rest is no rejected login.
	for _, frag := range []string{"user/pass", "wrong response on DESCRIBE", "login rejected by camera"} {
		if strings.Contains(msg, frag) {
			t.Errorf("message %q looks like a rejected login (%q)", msg, frag)
		}
	}
}
