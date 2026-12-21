package wsproxy

import (
	"encoding/json"
	"testing"
)

func TestVideoOnly(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		// go2rtc v1.11.0 knows exactly avc1.640029 and hvc1.1.6.L153.B0; any
		// other name matches nothing there, and a list that matches nothing
		// gets go2rtc's default consumer, which adds AAC audio. So only
		// those two names pass, and a list without either is refused.
		{`{"type":"mse","value":"avc1.640029,avc1.64002A,mp4a.40.2,flac"}`, "avc1.640029", true},
		{`{"type":"mse","value":"avc1.640029,avc1.64002A,avc1.640033,hvc1.1.6.L153.B0,mp4a.40.2,mp4a.40.5,flac,opus"}`, "avc1.640029,hvc1.1.6.L153.B0", true},
		{`{"type":"mse","value":"hvc1.1.6.L153.B0,opus"}`, "hvc1.1.6.L153.B0", true},
		{`{"type":"mse","value":"hev1.1.6.L153.B0,mp4a.40.5"}`, "", false},
		{`{"type":"mse","value":"avc1.42E01E"}`, "", false},
		{`{"type":"mse","value":" avc1.640029 "}`, "avc1.640029", true},
		{`{"type":"mse","value":"mp4a.40.2"}`, "", false},
		{`{"type":"mse","value":""}`, "", false},
		{`{"type":"mse"}`, "", false},
		{`not json`, "", false},
	} {
		out, ok := VideoOnly([]byte(c.in))
		if ok != c.ok {
			t.Errorf("%s: ok %v", c.in, ok)
			continue
		}
		if !ok {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		if m["type"] != "mse" || m["value"] != c.want {
			t.Errorf("%s: got %s", c.in, out)
		}
	}
}
