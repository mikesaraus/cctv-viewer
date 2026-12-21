package budget

import (
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestBudgetGapAndWindow(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	b := New(20*time.Second, 10*time.Minute, 6, c.now)

	if _, ok := b.Take("tc70"); !ok {
		t.Fatal("first Take should succeed")
	}
	c.advance(5 * time.Second)
	if w := b.Peek("tc70"); w != 15*time.Second {
		t.Fatalf("Peek = %v, want 15s", w)
	}
	if ra, ok := b.Take("tc70"); ok || ra != 15*time.Second {
		t.Fatalf("Take at +5s = %v,%v want 15s,false", ra, ok)
	}
	// a refused Take records nothing: +20s is ok
	for _, at := range []int{20, 40, 60, 80, 100} {
		c.t = time.Unix(1000, 0).Add(time.Duration(at) * time.Second)
		if ra, ok := b.Take("tc70"); !ok {
			t.Fatalf("Take at +%ds refused (retry %v)", at, ra)
		}
	}
	c.t = time.Unix(1000, 0).Add(120 * time.Second)
	if ra, ok := b.Take("tc70"); ok || ra != 480*time.Second {
		t.Fatalf("seventh Take = %v,%v want 480s,false", ra, ok)
	}
	// other streams are independent
	if _, ok := b.Take("other"); !ok {
		t.Fatal("other stream should be independent")
	}
	// first Take leaves the window at +600s
	c.t = time.Unix(1000, 0).Add(600 * time.Second)
	if _, ok := b.Take("tc70"); !ok {
		t.Fatal("Take after first leaves window should succeed")
	}
}
