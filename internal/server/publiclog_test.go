package server

import (
	"fmt"
	"testing"
	"time"
)

func TestPublicLogSumsAtMostOncePerInterval(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	var lines []string
	l := &pubLog{every: time.Minute, now: func() time.Time { return now },
		logf: func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }}

	l.add(pubOpened) // the first event logs at once
	l.add(pubOpened)
	l.add(pubBusy)
	l.add(pubNotPublic)
	if len(lines) != 1 || lines[0] != "public: 1 stream opened, 0 refused (viewer limit), 0 refused (not public)" {
		t.Fatalf("lines %q", lines)
	}
	now = now.Add(61 * time.Second)
	l.add(pubBusy)
	if len(lines) != 2 || lines[1] != "public: 1 stream opened, 2 refused (viewer limit), 1 refused (not public) in the last 1 min" {
		t.Fatalf("lines %q", lines)
	}
	now = now.Add(10 * time.Second)
	l.add(pubOpened)
	if len(lines) != 2 {
		t.Fatalf("logged again within the minute: %q", lines)
	}
}

func TestPublicLogNilLogfIsSilent(t *testing.T) {
	l := &pubLog{every: time.Minute, now: time.Now}
	l.add(pubOpened) // no panic
}
