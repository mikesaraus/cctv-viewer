package v380run

import "testing"

func TestFrameNoise(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"18:01:02.123 TRC [exec] [FRAME] unknown type=0x0A len=1316\n", true},
		{"[FRAME] unknown type=0xFE len=8\n", true},
		{"[FRAME] unknown type=0x0a len=8", true},
		{"18:01:02.123 TRC [exec] [STREAM] login OK\n", false},
		{"18:01:02.123 TRC [exec] [v380-run] camera disconnected 3 s ago; resting 22 s more, not logging in yet\n", false},
		// an error that happens to quote a frame line is kept
		{`18:01:02 WRN producer.go:170 > error="exec/pipe: read |0: i/o timeout\n[FRAME] unknown type=0x0A len=8\n" url=exec:x` + "\n", false},
		{"[FRAME] unknown type=0x0A len=8 and more\n", false},
	} {
		if got := FrameNoise([]byte(tc.line)); got != tc.want {
			t.Errorf("FrameNoise(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}
