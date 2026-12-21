// Package v380run builds the V380Decoder command line for go2rtc's exec:
// source. The camera password goes to the decoder in V380_PASSWORD, never on
// the command line, and the decoder gets no other secret from our environment.
package v380run

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Cmd is what v380-run runs.
type Cmd struct {
	Path   string   // the decoder
	Argv   []string // its argv, Argv[0] = Path
	Env    []string // only PATH, HOME, DOTNET_* and V380_PASSWORD
	Device string   // the V380 device id
	// StateDir (optional) holds the per-camera state files of Begin; the
	// decoder then waits Rest after the camera's last disconnect.
	StateDir string
	Rest     time.Duration
}

// Build parses the v380-run flags (--id --user --ip --port --pass-env
// --decoder, optional --state-dir --rest) and returns what to run: the
// decoder with an environment holding only PATH, HOME, DOTNET_* and
// V380_PASSWORD (the value of the variable named by --pass-env, looked up in
// environ).
func Build(args []string, environ []string) (*Cmd, error) {
	fs := flag.NewFlagSet("v380-run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var id, user, ip, port, passEnv, decoder, stateDir string
	var rest time.Duration
	fs.StringVar(&stateDir, "state-dir", "", "directory of the per-camera rest state")
	fs.DurationVar(&rest, "rest", 0, "how long the camera rests after a disconnect (with --state-dir)")
	fs.StringVar(&id, "id", "", "V380 device id")
	fs.StringVar(&user, "user", "", "V380 username")
	fs.StringVar(&ip, "ip", "", "camera IP address")
	fs.StringVar(&port, "port", "", "camera port")
	fs.StringVar(&passEnv, "pass-env", "", "name of the variable holding the camera password")
	fs.StringVar(&decoder, "decoder", "", "path of V380Decoder")
	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("v380-run: %v", err)
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("v380-run: unexpected argument %q", fs.Arg(0))
	}
	for _, f := range []struct{ name, v string }{
		{"id", id}, {"user", user}, {"ip", ip}, {"port", port}, {"pass-env", passEnv}, {"decoder", decoder},
	} {
		if f.v == "" {
			return nil, fmt.Errorf("v380-run: --%s is required", f.name)
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("v380-run: --port must be 1-65535")
	}

	var pass string
	found := false
	for _, e := range environ {
		if k, v, _ := strings.Cut(e, "="); k == passEnv {
			pass, found = v, true // the last one wins, as in os.Getenv
		}
	}
	if !found || pass == "" {
		return nil, fmt.Errorf("v380-run: environment variable %s is not set", passEnv)
	}
	if rest < 0 {
		return nil, fmt.Errorf("v380-run: --rest must not be negative")
	}
	var env []string
	for _, e := range environ {
		k, _, _ := strings.Cut(e, "=")
		if k == "PATH" || k == "HOME" || strings.HasPrefix(k, "DOTNET_") {
			env = append(env, e)
		}
	}
	env = append(env, "V380_PASSWORD="+pass)
	return &Cmd{
		Path:   decoder,
		Argv:   []string{decoder, "--id", id, "--username", user, "--ip", ip, "--port", port, "--output", "video"},
		Env:    env,
		Device: id, StateDir: stateDir, Rest: rest,
	}, nil
}
