package v380run

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var args = []string{"--id", "12345678", "--user", "12345678", "--ip", "192.168.20.152", "--port", "8800",
	"--pass-env", "V380_152_PASS", "--decoder", "/opt/v380/V380Decoder"}

var environ = []string{
	"PATH=/usr/bin:/bin", "HOME=/home/x", "DOTNET_ROOT=/opt/dotnet", "SHELL=/bin/sh",
	"V380_152_PASS=pw", "TC70_USER=fakeuser", "TC70_PASS=fakepass", "SESSION_KEY=0011",
}

func TestV380RunBuild(t *testing.T) {
	c, err := Build(args, environ)
	if err != nil {
		t.Fatal(err)
	}
	path, argv, env := c.Path, c.Argv, c.Env
	if c.Device != "12345678" || c.StateDir != "" || c.Rest != 0 {
		t.Errorf("device %q, state dir %q, rest %v", c.Device, c.StateDir, c.Rest)
	}
	if path != "/opt/v380/V380Decoder" {
		t.Errorf("path = %q", path)
	}
	wantArgv := []string{"/opt/v380/V380Decoder", "--id", "12345678", "--username", "12345678",
		"--ip", "192.168.20.152", "--port", "8800", "--output", "video"}
	if !reflect.DeepEqual(argv, wantArgv) {
		t.Errorf("argv = %q\nwant  %q", argv, wantArgv)
	}
	for _, a := range argv {
		if a == "pw" || strings.Contains(a, "password") {
			t.Errorf("argv carries the password: %q", argv)
		}
	}
	wantEnv := []string{"PATH=/usr/bin:/bin", "HOME=/home/x", "DOTNET_ROOT=/opt/dotnet", "V380_PASSWORD=pw"}
	if !reflect.DeepEqual(env, wantEnv) {
		t.Errorf("env = %q\nwant %q", env, wantEnv)
	}
	for _, e := range env {
		if strings.HasPrefix(e, "TC70_PASS") || strings.HasPrefix(e, "SESSION_KEY") || strings.HasPrefix(e, "V380_152_PASS") {
			t.Errorf("env leaks %q", e)
		}
	}
}

func TestV380RunBuildMissingPassword(t *testing.T) {
	env := slices.DeleteFunc(slices.Clone(environ), func(e string) bool { return strings.HasPrefix(e, "V380_152_PASS=") })
	env = append(env, "OTHER=pw")
	_, err := Build(args, env)
	if err == nil {
		t.Fatal("no error when the password variable is missing")
	}
	if !strings.Contains(err.Error(), "V380_152_PASS") {
		t.Errorf("error %q does not name the variable", err)
	}
	if strings.Contains(err.Error(), "pw") || strings.Contains(err.Error(), "fakepass") {
		t.Errorf("error %q carries a value", err)
	}
	// Set but empty counts as missing.
	if _, err := Build(args, append(env, "V380_152_PASS=")); err == nil {
		t.Error("no error for an empty password variable")
	}
}

func TestV380RunBuildBadArgs(t *testing.T) {
	cases := map[string][]string{
		"missing --decoder": args[:len(args)-2],
		"unknown flag":      append(slices.Clone(args), "--password", "pw"),
		"extra argument":    append(slices.Clone(args), "stray"),
		"negative rest":     append(slices.Clone(args), "--rest", "-1s"),
		"bad rest":          append(slices.Clone(args), "--rest", "soon"),
		"bad port":          {"--id", "1", "--user", "1", "--ip", "127.0.0.1", "--port", "x", "--pass-env", "V380_152_PASS", "--decoder", "/d"},
	}
	for name, a := range cases {
		_, err := Build(a, environ)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if strings.Contains(err.Error(), "pw") {
			t.Errorf("%s: error %q carries a value", name, err)
		}
	}
}

func TestV380RunBuildRest(t *testing.T) {
	c, err := Build(append(slices.Clone(args), "--state-dir", "/run/x", "--rest", "30s"), environ)
	if err != nil {
		t.Fatal(err)
	}
	if c.StateDir != "/run/x" || c.Rest != 30*time.Second {
		t.Errorf("state dir %q, rest %v", c.StateDir, c.Rest)
	}
}
