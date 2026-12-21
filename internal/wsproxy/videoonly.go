package wsproxy

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"strings"
)

// videoCodecs are the video codec names go2rtc v1.11.0 recognises in an mse
// request (pkg/mp4 MimeH264, MimeH265), matched exactly. go2rtc ignores any
// other name, and a request it recognises nothing in gets its default
// consumer, which includes AAC audio (mp4.NewConsumer(nil)); so a prefix
// match ("avc1.42E01E") would let a public viewer have the sound.
var videoCodecs = map[string]bool{"avc1.640029": true, "hvc1.1.6.L153.B0": true}

// VideoOnly is a Filter for public viewers: it keeps only the video codecs
// go2rtc recognises (videoCodecs) of an mse request, so go2rtc sends no audio
// track. A request left with none, or with no codec list, is refused.
func VideoOnly(payload []byte) ([]byte, bool) {
	var m map[string]any
	if json.Unmarshal(payload, &m) != nil {
		return nil, false
	}
	v, _ := m["value"].(string)
	var keep []string
	for _, c := range strings.Split(v, ",") {
		c = strings.TrimSpace(c)
		if videoCodecs[c] {
			keep = append(keep, c)
		}
	}
	if len(keep) == 0 {
		return nil, false
	}
	m["value"] = strings.Join(keep, ",")
	out, err := json.Marshal(m)
	return out, err == nil
}

// writeMaskedText writes payload as one masked text frame, as a client must.
func writeMaskedText(w io.Writer, payload []byte) error {
	hdr := []byte{0x80 | opText}
	switch n := len(payload); {
	case n <= 125:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		return errFrame // mse requests are at most maxText bytes
	}
	var key [4]byte
	if _, err := rand.Read(key[:]); err != nil {
		return err
	}
	frame := append(hdr, key[:]...)
	for i, b := range payload {
		frame = append(frame, b^key[i%4])
	}
	_, err := w.Write(frame)
	return err
}
