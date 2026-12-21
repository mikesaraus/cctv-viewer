package server

import (
	"sync"
	"time"
)

// pubEvent is a public stream event counted for the log.
type pubEvent int

const (
	pubOpened    pubEvent = iota // a public stream opened
	pubBusy                      // refused: the viewer limit is reached
	pubNotPublic                 // refused: the stream is not in the public view
)

// pubLog counts public stream opens and refusals and logs the counts at
// most once per interval, on the next event (not per frame, and no client
// details: the HTTP log already has the remote address).
type pubLog struct {
	every time.Duration
	now   func() time.Time
	logf  func(string, ...any)

	mu     sync.Mutex
	n      [3]int
	last   time.Time // when the last line was written; zero: none yet
	logged bool
}

func newPubLog(logf func(string, ...any)) *pubLog {
	return &pubLog{every: time.Minute, now: time.Now, logf: logf}
}

func (l *pubLog) add(e pubEvent) {
	if l.logf == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.n[e]++
	now := l.now()
	if l.logged && now.Sub(l.last) < l.every {
		return
	}
	s := ""
	if l.n[pubOpened] != 1 {
		s = "s"
	}
	f, a := "public: %d stream%s opened, %d refused (viewer limit), %d refused (not public)", []any{l.n[pubOpened], s, l.n[pubBusy], l.n[pubNotPublic]}
	if l.logged {
		f, a = f+" in the last %d min", append(a, int(now.Sub(l.last)/time.Minute))
	}
	l.logf(f, a...)
	l.n, l.last, l.logged = [3]int{}, now, true
}
