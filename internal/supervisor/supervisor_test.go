package supervisor

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-go2rtc.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSupervisorRestartsAndMasks(t *testing.T) {
	out := &syncBuf{}
	var lines []string
	var mu sync.Mutex
	s := &Supervisor{
		Bin:          script(t, "echo 'connect rtsp://u:p@h/x'\nexit 1\n"),
		ConfigPath:   "unused.yaml",
		Out:          out,
		OnLine:       func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() },
		RestartDelay: 100 * time.Millisecond,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := out.String()
	if n := strings.Count(got, "rtsp://***@h/x"); n < 2 {
		t.Errorf("started %d times within 3 s, want >= 2; output:\n%s", n, got)
	}
	if strings.Contains(got, "u:p@") {
		t.Errorf("output leaks credentials:\n%s", got)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, l := range lines {
		if strings.Contains(l, "u:p@") {
			t.Errorf("OnLine got unmasked line %q", l)
		}
	}
}

func TestSupervisorPassesConfigAndEnv(t *testing.T) {
	out := &syncBuf{}
	s := &Supervisor{
		Bin:          script(t, "echo \"args=$* key=$CAM_KEY\"\nexit 0\n"),
		ConfigPath:   "/run/go2rtc.yaml",
		Env:          []string{"CAM_KEY=k1", "PATH=" + os.Getenv("PATH")},
		Out:          out,
		RestartDelay: time.Hour,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	waitOutput(t, out, "exited")
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out.String(), "args=-config /run/go2rtc.yaml key=k1") {
		t.Errorf("output: %q", out.String())
	}
}

func waitOutput(t *testing.T, out *syncBuf, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("output never contained %q: %q", want, out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSupervisorStopsChildWithSIGTERMThenSIGKILL(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	// Ignores SIGTERM; the supervisor must SIGKILL it after KillAfter.
	bin := script(t, "trap '' TERM\necho $$ > "+pidFile+"\necho ready\nwhile :; do sleep 0.05; done\n")
	out := &syncBuf{}
	s := &Supervisor{Bin: bin, ConfigPath: "x", Out: out, RestartDelay: time.Hour, KillAfter: 200 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	waitOutput(t, out, "ready")
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if el := time.Since(start); el < 150*time.Millisecond {
		t.Errorf("returned after %v: child ignoring SIGTERM should be killed only after KillAfter", el)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("child %d still running after Run returned", pid)
	}
}

func TestSupervisorStartFailure(t *testing.T) {
	s := &Supervisor{Bin: filepath.Join(t.TempDir(), "missing"), Out: &syncBuf{}, RestartDelay: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Run(ctx); err == nil {
		t.Fatal("Run with a missing binary returned nil")
	}
}

// grandchild starts a child of the script that ignores SIGTERM (like a hung
// decoder) and records its pid.
func grandchildScript(t *testing.T, pidFile, tail string) string {
	return script(t, "(trap '' TERM; exec sleep 30) &\necho $! > "+pidFile+"\necho ready\n"+tail)
}

func readPid(t *testing.T, pidFile string) int {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// assertGone waits briefly for init to reap a killed orphan.
func assertGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("grandchild %d still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSupervisorStopsProcessGroupOnCancel(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	out := &syncBuf{}
	s := &Supervisor{Bin: grandchildScript(t, pidFile, "wait\n"), ConfigPath: "x", Out: out,
		RestartDelay: time.Hour, KillAfter: 200 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	waitOutput(t, out, "ready")
	pid := readPid(t, pidFile)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	assertGone(t, pid)
}

func TestSupervisorStopsLeftoversAfterUnexpectedExit(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	out := &syncBuf{}
	s := &Supervisor{Bin: grandchildScript(t, pidFile, "exit 1\n"), ConfigPath: "x", Out: out,
		RestartDelay: time.Hour, KillAfter: 200 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitOutput(t, out, "restarting in") // the leader exited and was reaped
	assertGone(t, readPid(t, pidFile))
}

// startRun runs s until the returned stop func is called (which returns Run's result).
func startRun(t *testing.T, s *Supervisor) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	var once sync.Once
	var res error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case res = <-done:
			case <-time.After(10 * time.Second):
				t.Error("Run did not return")
			}
		})
		return res
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

// waitRunning polls until Restart no longer says ErrNotRunning.
func TestRestartUsesNewEnv(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	out := &syncBuf{}
	s := &Supervisor{
		Bin:        script(t, "(trap '' TERM; exec sleep 30) &\necho $! > "+pidFile+"\necho \"x=$X\"\nwhile :; do sleep 0.05; done\n"),
		ConfigPath: "x", Env: []string{"X=1", "PATH=" + os.Getenv("PATH")},
		Out: out, RestartDelay: time.Hour, KillAfter: 200 * time.Millisecond,
	}
	stop := startRun(t, s)
	waitOutput(t, out, "x=1")
	first := readPid(t, pidFile)
	if err := s.Restart([]string{"X=2", "PATH=" + os.Getenv("PATH")}); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	waitOutput(t, out, "x=2")
	assertGone(t, first) // the first child's group, grandchild included
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestRestartReturnsStartError(t *testing.T) {
	bin := script(t, "echo ready\nwhile :; do sleep 0.05; done\n")
	out := &syncBuf{}
	s := &Supervisor{Bin: bin, ConfigPath: "x", Out: out, RestartDelay: 50 * time.Millisecond, KillAfter: 200 * time.Millisecond}
	stop := startRun(t, s)
	waitOutput(t, out, "ready")
	if err := os.Chmod(bin, 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.Restart(nil)
	if err == nil || !errors.Is(err, errStart) {
		t.Fatalf("Restart = %v, want errStart", err)
	}
	// Run keeps going: repair the binary and it is started again after RestartDelay.
	if err := os.Chmod(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	waitCount(t, out, "ready", 2)
	if err := stop(); err != nil {
		t.Fatalf("Run after a failed Restart returned %v, want nil", err)
	}
}

func waitCount(t *testing.T, out *syncBuf, want string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(out.String(), want) < n {
		if time.Now().After(deadline) {
			t.Fatalf("output never had %d x %q: %q", n, want, out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRestartNotRunning(t *testing.T) {
	s := &Supervisor{Bin: script(t, "echo ready\nwhile :; do sleep 0.05; done\n"), ConfigPath: "x", Out: &syncBuf{}, RestartDelay: time.Hour}
	if err := s.Restart(nil); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("before Run: %v", err)
	}
	out := &syncBuf{}
	s.Out = out
	stop := startRun(t, s)
	waitOutput(t, out, "ready")
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.Restart(nil); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("after Run: %v", err)
	}
}

// A Restart while the child has exited and Run waits out RestartDelay starts
// the new child at once.
func TestRestartSkipsRestartDelay(t *testing.T) {
	out := &syncBuf{}
	s := &Supervisor{Bin: script(t, "echo \"x=$X\"\nexit 1\n"), ConfigPath: "x",
		Env: []string{"X=1", "PATH=" + os.Getenv("PATH")}, Out: out, RestartDelay: time.Hour}
	startRun(t, s)
	waitOutput(t, out, "restarting in")
	if err := s.Restart([]string{"X=2", "PATH=" + os.Getenv("PATH")}); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	waitOutput(t, out, "x=2")
}

func TestRestartConcurrent(t *testing.T) {
	out := &syncBuf{}
	s := &Supervisor{Bin: script(t, "echo \"x=$X\"\nwhile :; do sleep 0.05; done\n"), ConfigPath: "x",
		Env: []string{"X=0", "PATH=" + os.Getenv("PATH")}, Out: out, RestartDelay: time.Hour, KillAfter: 200 * time.Millisecond}
	startRun(t, s)
	waitOutput(t, out, "x=0")
	var wg sync.WaitGroup
	for i := 1; i <= 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Restart([]string{"X=" + strconv.Itoa(i), "PATH=" + os.Getenv("PATH")}); err != nil {
				t.Errorf("Restart %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	// Each Restart stopped the child its predecessor started: 4 stops, and
	// the last child (whichever call was served last) is the one left running.
	waitCount(t, out, "with a new config", 4)
	waitCount(t, out, "x=", 2)
}
