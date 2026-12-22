//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
	"time"
)

// configureExecProcessGroup puts --exec commands in their own process group so
// cancelling the watch context kills the entire child tree (not just sh).
func configureExecProcessGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		return syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
	c.WaitDelay = 2 * time.Second
}
