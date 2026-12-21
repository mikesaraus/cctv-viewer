// Package supervisor runs go2rtc as a child process, restarts it when it
// exits and masks credentials in everything it prints.
package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"cctv-viewer/internal/mask"
)

// DefaultKillAfter is how long a stopping child gets between SIGTERM and SIGKILL.
const DefaultKillAfter = 5 * time.Second

type Supervisor struct {
	Bin, ConfigPath string        // runs: Bin -config ConfigPath
	Env             []string      // child environment; nil inherits ours
	Out             io.Writer     // child stdout+stderr and our notes, masked line by line
	OnLine          func(string)  // optional: each masked line
	RestartDelay    time.Duration // wait before restarting an exited child
	KillAfter       time.Duration // SIGTERM -> SIGKILL; 0 means DefaultKillAfter

	restartMu sync.Mutex // serialises Restart
	mu        sync.Mutex // guards reqs, done
	reqs      chan *restartReq
	done      chan struct{} // closed when Run returns
	started   int           // children started so far; only Run touches it
}

// ErrNotRunning is what Restart returns when Run is not running.
var ErrNotRunning = errors.New("supervisor: not running")

// restartReq asks Run to replace the child. reply gets the new child's start
// result (nil, an errStart error, or ErrNotRunning if Run ended first).
type restartReq struct {
	env   []string
	reply chan error
}

func (r *restartReq) answer(err error) {
	if r != nil {
		r.reply <- err // buffered, one answer
	}
}

// Run starts the child and restarts it RestartDelay after every exit, until
// ctx is done. Then it sends SIGTERM to the child's process group (go2rtc and
// the decoders it started), SIGKILL after KillAfter, and returns nil once the
// child is reaped. It returns an error only if the very first start fails; a
// later failed start (after Restart) is logged and retried after RestartDelay.
func (s *Supervisor) Run(ctx context.Context) error {
	reqs := make(chan *restartReq)
	done := make(chan struct{})
	s.mu.Lock()
	s.reqs, s.done = reqs, done
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.reqs, s.done = nil, nil
		s.mu.Unlock()
		close(done)
	}()

	env := s.Env
	var req *restartReq // restart whose new child is about to start
	first := true
	for {
		next, err := s.runOnce(ctx, env, req, reqs, first)
		first = false
		if ctx.Err() != nil {
			// A restart taken while stopping never got its child.
			next.answer(ErrNotRunning)
			return nil
		}
		if errors.Is(err, errStart) && s.started == 0 {
			return err
		}
		if next != nil {
			req, env = next, next.env
			continue
		}
		req = nil
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(s.RestartDelay):
		case r := <-reqs: // restart during the delay: start now
			req, env = r, r.env
		}
	}
}

// Restart stops the current child like a ctx cancel does and starts a new one
// with env (the config file is read again at the start). It returns the new
// child's start result: an errStart-wrapped error if it cannot start, in
// which case Run retries after RestartDelay. It returns ErrNotRunning when Run
// is not running. Concurrent calls are served one after the other.
func (s *Supervisor) Restart(env []string) error {
	s.restartMu.Lock()
	defer s.restartMu.Unlock()
	s.mu.Lock()
	reqs, done := s.reqs, s.done
	s.mu.Unlock()
	if reqs == nil {
		return ErrNotRunning
	}
	req := &restartReq{env: env, reply: make(chan error, 1)}
	select {
	case reqs <- req:
	case <-done:
		return ErrNotRunning
	}
	return <-req.reply
}

var errStart = errors.New("supervisor: cannot start")

// runOnce runs one child. req (may be nil) is answered with the start result.
// If a Restart arrives while the child runs, the child is stopped and that
// request is returned, to be started next.
func (s *Supervisor) runOnce(ctx context.Context, env []string, req *restartReq, reqs <-chan *restartReq, first bool) (*restartReq, error) {
	out := mask.NewWriter(s.Out, s.OnLine)
	defer out.Close()
	killAfter := s.KillAfter
	if killAfter <= 0 {
		killAfter = DefaultKillAfter
	}
	cmd := exec.Command(s.Bin, "-config", s.ConfigPath)
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = out
	// Own process group, so stopping go2rtc also reaches the decoders it runs.
	cmd.SysProcAttr = sysProcAttr()
	// Don't let a leftover grandchild holding the output pipe block Wait.
	cmd.WaitDelay = killAfter
	if err := cmd.Start(); err != nil {
		err = fmt.Errorf("%w %s: %v", errStart, s.Bin, err)
		req.answer(err)
		if !first {
			fmt.Fprintf(out, "supervisor: %v; retrying in %s\n", err, s.RestartDelay)
		}
		return nil, err
	}
	s.started++
	req.answer(nil)
	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var err error
	var next *restartReq
	select {
	case err = <-done:
		// Exited on its own: stop any decoder it left behind, so the restarted
		// go2rtc does not log in to a camera that is still held.
		if stopGroup(pgid, time.Now().Add(killAfter)) {
			fmt.Fprintf(out, "supervisor: processes left by %s did not stop within %s; killed\n", s.Bin, killAfter)
		}
		fmt.Fprintf(out, "supervisor: %s exited (%s); restarting in %s\n", s.Bin, exitText(err), s.RestartDelay)
		return nil, err
	case next = <-reqs:
		fmt.Fprintf(out, "supervisor: restarting %s with a new config\n", s.Bin)
	case <-ctx.Done():
	}
	deadline := time.Now().Add(killAfter)
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	select {
	case err = <-done:
	case <-time.After(killAfter):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		fmt.Fprintf(out, "supervisor: %s did not stop within %s; killed\n", s.Bin, killAfter)
		err = <-done
	}
	// The leader is reaped; its decoders may still be logging out.
	if stopGroup(pgid, deadline) {
		fmt.Fprintf(out, "supervisor: processes left by %s did not stop within %s; killed\n", s.Bin, killAfter)
	}
	return next, err
}

// stopGroup sends SIGTERM to what is left of the process group, waits until
// it is empty or deadline passes, then sends SIGKILL. It reports whether
// SIGKILL was needed. Call it only after the group leader has been reaped.
func stopGroup(pgid int, deadline time.Time) (killed bool) {
	if syscall.Kill(-pgid, syscall.SIGTERM) == syscall.ESRCH {
		return false
	}
	for time.Now().Before(deadline) {
		if syscall.Kill(-pgid, 0) == syscall.ESRCH {
			return false
		}
		time.Sleep(pollEvery)
	}
	return syscall.Kill(-pgid, syscall.SIGKILL) == nil
}

const pollEvery = 50 * time.Millisecond

func exitText(err error) string {
	if err == nil {
		return "status 0"
	}
	return err.Error()
}
