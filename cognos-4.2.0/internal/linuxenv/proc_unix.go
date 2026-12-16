//go:build unix

package linuxenv

import (
	"os"
	"os/exec"
	"syscall"
)

// oNoFollow refuses to follow a symlink at the final path component
// (extraction hardening: a tar entry must never write through a link).
const oNoFollow = os.O_CREATE | syscall.O_NOFOLLOW

// setProcessGroup puts the child in its own process group so a timeout
// or cancellation can kill the whole tree (shell + children), not just
// the shell.
func setProcessGroup(c *exec.Cmd) {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.Setpgid = true
}

func killProcessGroup(c *exec.Cmd) {
	if c.Process == nil {
		return
	}
	pgid, err := syscall.Getpgid(c.Process.Pid)
	if err != nil {
		_ = c.Process.Kill()
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}
