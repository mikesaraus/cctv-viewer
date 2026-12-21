package v380run

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeDecoder writes a script that records its environment, prints "video",
// and on SIGTERM logs a goodbye and exits 0 (like patch 0004).
func fakeDecoder(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "decoder.sh")
	script := `#!/bin/sh
env > "` + dir + `/env"
trap 'echo "[STREAM] disconnected" >&2; exit 0' TERM
echo video
touch "` + dir + `/started"
while :; do sleep 0.05; done
`
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func waitFile(t *testing.T, p string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(p); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", p)
}

func TestRunForwardsSIGTERMAndRecordsTheDisconnect(t *testing.T) {
	dir := t.TempDir()
	dec := fakeDecoder(t, dir)
	c := &Cmd{Path: dec, Argv: []string{dec}, Env: []string{"PATH=/usr/bin:/bin", "V380_PASSWORD=pw"},
		Device: "7", StateDir: dir, Rest: 30 * time.Second}
	var out, errOut bytes.Buffer
	type result struct {
		code int
		err  error
	}
	res := make(chan result, 1)
	go func() {
		code, err := Run(c, &out, &errOut, time.Now)
		res <- result{code, err}
	}()
	waitFile(t, filepath.Join(dir, "started"))
	if _, err := Begin(dir, "7", 0, time.Now); !errors.Is(err, ErrBusy) {
		t.Errorf("while running: Begin err = %v, want ErrBusy", err)
	}
	syscall.Kill(os.Getpid(), syscall.SIGTERM) // as go2rtc's killsignal=15 does to v380-run
	var r result
	select {
	case r = <-res:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after SIGTERM")
	}
	if r.err != nil || r.code != 0 {
		t.Fatalf("code %d, err %v", r.code, r.err)
	}
	if out.String() != "video\n" || !strings.Contains(errOut.String(), "[STREAM] disconnected") {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}
	env, _ := os.ReadFile(filepath.Join(dir, "env"))
	if !strings.Contains(string(env), "V380_PASSWORD=pw") {
		t.Errorf("decoder env lacks the password variable")
	}
	var re *RestError
	if _, err := Begin(dir, "7", 30*time.Second, time.Now); !errors.As(err, &re) {
		t.Errorf("right after the decoder ended: Begin err = %v, want a RestError", err)
	}
}

func TestRunRefusesARestingCameraWithoutStartingTheDecoder(t *testing.T) {
	dir := t.TempDir()
	s, _ := Begin(dir, "7", 0, time.Now)
	s.End()
	dec := fakeDecoder(t, dir)
	c := &Cmd{Path: dec, Argv: []string{dec}, Device: "7", StateDir: dir, Rest: 30 * time.Second}
	code, err := Run(c, &bytes.Buffer{}, &bytes.Buffer{}, time.Now)
	var re *RestError
	if !errors.As(err, &re) || code == 0 {
		t.Fatalf("code %d, err %v, want a RestError", code, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
		t.Error("the decoder ran (a camera login) during the rest")
	}
}

func TestRunPassesTheDecodersExitCode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fail.sh")
	os.WriteFile(p, []byte("#!/bin/sh\nexit 3\n"), 0o700)
	code, err := Run(&Cmd{Path: p, Argv: []string{p}, Device: "7", StateDir: dir}, &bytes.Buffer{}, &bytes.Buffer{}, time.Now)
	if err != nil || code != 3 {
		t.Errorf("code %d, err %v, want 3", code, err)
	}
}
