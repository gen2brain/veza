//go:build !windows

package proc

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestShell(t *testing.T) {
	out, err := Shell(context.Background(), "echo one; echo two >&2").CombinedOutput()
	if err != nil || string(out) != "one\ntwo\n" {
		t.Errorf("output: %q, %v", out, err)
	}

	if err := Shell(context.Background(), "exit 3").Run(); err == nil {
		t.Error("a failing command gave no error")
	}

	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()

	if _, err := Shell(ctx, "sleep 30 & echo $! > "+pidFile+"; sleep 30 | cat").Output(); err == nil {
		t.Error("a stopped command gave no error")
	}

	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the stopped command held its output for %v", took)
	}

	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}

	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))

	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}

	if syscall.Kill(pid, 0) == nil {
		t.Errorf("the background child %d outlived its group", pid)
	}
}
