package v380run

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// Run runs the decoder and returns its exit code. With c.StateDir set it
// first checks the camera's rest (Begin; on a refusal the decoder never
// starts, so the camera sees no login) and records the disconnect when the
// decoder ends. v380-run stays the decoder's parent instead of exec'ing it,
// so it knows when the camera connection ended: it forwards SIGTERM, SIGINT
// and SIGHUP (go2rtc's killsignal=15) to the decoder, which then says goodbye
// to the camera (patch 0004) before it exits.
func Run(c *Cmd, stdout, stderr io.Writer, now func() time.Time) (int, error) {
	var sess *Session
	if c.StateDir != "" {
		s, err := Begin(c.StateDir, c.Device, c.Rest, now)
		if err != nil {
			return 1, err
		}
		sess = s
	}
	cmd := exec.Command(c.Path)
	cmd.Args, cmd.Env = c.Argv, c.Env
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if sess != nil {
		cmd.ExtraFiles = []*os.File{sess.File()} // the lock lasts as long as the decoder
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		if sess != nil {
			sess.f.Close() // no connection was made: nothing to rest from
		}
		return 1, fmt.Errorf("v380-run: start %s: %w", c.Path, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	for waiting := true; waiting; {
		select {
		case s := <-sigs:
			_ = cmd.Process.Signal(s)
		case err = <-done:
			waiting = false
		}
	}
	if sess != nil {
		if e := sess.End(); e != nil {
			fmt.Fprintf(stderr, "[v380-run] cannot record the disconnect time: %v\n", e)
		}
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		if code := exit.ExitCode(); code > 0 {
			return code, nil
		}
		return 1, nil // killed by a signal
	default:
		return 1, err
	}
}
