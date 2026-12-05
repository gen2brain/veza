//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
	"time"
)

const (
	shell = "/bin/sh"
	flag  = "-c"
)

func group(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		pid := cmd.Process.Pid

		time.AfterFunc(killWait, func() {
			if syscall.Kill(-pid, 0) == nil {
				syscall.Kill(-pid, syscall.SIGKILL)
			}
		})

		return syscall.Kill(-pid, syscall.SIGTERM)
	}
}
