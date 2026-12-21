package v380run

import "regexp"

// frameNoise matches the decoder's note for every packet it skips, which
// ends the line: "[FRAME] unknown type=0x0A len=1316". go2rtc (exec at trace)
// passes it on many times a second while a V380 is watched.
var frameNoise = regexp.MustCompile(`\[FRAME\] unknown type=0x[0-9A-Fa-f]+ len=\d+\r?\n?$`)

// FrameNoise reports whether a go2rtc output line is only that note, so the
// gateway can leave it out of the terminal and the log file. A line that
// quotes it inside an error is kept.
func FrameNoise(line []byte) bool { return frameNoise.Match(line) }
