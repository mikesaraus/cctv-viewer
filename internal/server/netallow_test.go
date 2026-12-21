package server

import (
	"net/http/httptest"
	"testing"
)

func TestAllowed(t *testing.T) {
	p, _ := ParsePrefixes("192.168.0.0/24")
	for addr, want := range map[string]bool{
		"127.0.0.1:1": true, "127.5.5.5:1": true, "[::1]:1": true, "[::ffff:127.0.0.1]:1": true,
		"192.168.0.7:1": true, "[::ffff:192.168.0.7]:1": true,
		"192.168.1.7:1": false, "192.168.20.5:1": false, "8.8.8.8:1": false, "garbage": false, "": false,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		r.Header.Set("X-Forwarded-For", "192.168.0.5")
		if got := allowed(r, p); got != want {
			t.Errorf("%q: %v, want %v", addr, got, want)
		}
	}
}
