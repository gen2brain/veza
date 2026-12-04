//go:build !windows

package main

import (
	"os/exec"
	"syscall"
	"time"
)

const killWait = 3 * time.Second

func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = killWait
	cmd.Cancel = func() error {
		pid := cmd.Process.Pid
		time.AfterFunc(killWait, func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })

		return syscall.Kill(-pid, syscall.SIGTERM)
	}
}
