//go:build !windows

package proc

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func shellCommand(ctx context.Context, command string) *exec.Cmd {
	return exec.CommandContext(ctx, "/bin/sh", "-c", command)
}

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
