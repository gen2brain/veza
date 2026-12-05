// Package proc runs shell commands in a process group of their own.
package proc

import (
	"context"
	"os/exec"
	"time"
)

const killWait = 3 * time.Second

// Shell returns the command run by the system shell; when ctx ends its whole process group is stopped.
func Shell(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, shell, flag, command)
	cmd.WaitDelay = killWait
	group(cmd)

	return cmd
}
