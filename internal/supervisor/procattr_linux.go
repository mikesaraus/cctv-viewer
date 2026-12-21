package supervisor

import "syscall"

// sysProcAttr puts the child in its own process group and has the kernel
// SIGKILL it if the gateway dies without stopping it (otherwise an orphaned
// go2rtc would keep the ports and camera sources). Pdeathsig reaches only
// go2rtc; its decoders then lose their output pipe. On the Pi the systemd unit
// must keep the default KillMode=control-group, so stopping the service also
// kills anything left in the cgroup.
//
// Pdeathsig fires when the starting OS thread exits; Go only ends threads of
// goroutines that exit while locked (runtime.LockOSThread), which we never do.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
