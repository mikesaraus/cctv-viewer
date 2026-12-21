//go:build !linux

package supervisor

import "syscall"

// sysProcAttr puts the child in its own process group. (No Pdeathsig outside
// Linux: on the Mac, an orphaned go2rtc after a gateway crash must be stopped
// by hand.)
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
