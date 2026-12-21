package v380run

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A V380 that gets a new login within seconds of a disconnect may close its
// port 8800 until it is power-cycled (decisions R-V1). The gateway's hub rests
// a camera before its own logins, but go2rtc also reconnects a failed exec
// source by itself, at once. So v380-run, the last step before the camera,
// checks the rest too: it keeps one state file per camera in the run
// directory, locked while a decoder runs and holding the time the last one
// ended.

// ErrBusy: another decoder for this camera is still running (or still
// saying goodbye to the camera).
var ErrBusy = errors.New("[v380-run] another decoder for this camera is still running; not logging in")

// RestError: the camera's last connection ended less than the rest ago.
type RestError struct{ Ago, Left time.Duration }

func (e *RestError) Error() string {
	return fmt.Sprintf("[v380-run] camera disconnected %d s ago; resting %d s more, not logging in yet",
		int(e.Ago.Round(time.Second)/time.Second), int((e.Left+time.Second-1)/time.Second))
}

var safeDevice = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Session is one decoder run's hold on its camera.
type Session struct {
	f   *os.File
	now func() time.Time
}

// Begin locks the state file of camera device in dir and checks that its last
// connection ended at least rest ago. A clock that went back counts as rested.
func Begin(dir, device string, rest time.Duration, now func() time.Time) (*Session, error) {
	if !safeDevice.MatchString(device) {
		return nil, fmt.Errorf("[v380-run] device id %q is not letters, digits, - or _", device)
	}
	f, err := os.OpenFile(filepath.Join(dir, "v380-"+device+".state"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("[v380-run] state file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("[v380-run] state file lock: %w", err)
	}
	buf := make([]byte, 32)
	n, _ := f.ReadAt(buf, 0)
	if ns, err := strconv.ParseInt(strings.TrimSpace(string(buf[:n])), 10, 64); err == nil {
		ago := now().Sub(time.Unix(0, ns))
		if ago >= 0 && ago < rest {
			f.Close()
			return nil, &RestError{Ago: ago, Left: rest - ago}
		}
	}
	return &Session{f: f, now: now}, nil
}

// File is the locked state file. Passed to the decoder (ExtraFiles), it keeps
// the camera locked while a decoder outlives v380-run.
func (s *Session) File() *os.File { return s.f }

// End records now as the camera's disconnect time and lets go of the lock.
func (s *Session) End() error {
	defer s.f.Close()
	if err := s.f.Truncate(0); err != nil {
		return err
	}
	_, err := s.f.WriteAt([]byte(strconv.FormatInt(s.now().UnixNano(), 10)+"\n"), 0)
	return err
}
