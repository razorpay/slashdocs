//go:build windows

package cli

import (
	"os/exec"
	"time"
)

func configureExecProcessGroup(c *exec.Cmd) {
	c.WaitDelay = 2 * time.Second
}
