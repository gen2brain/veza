package sshconn

import (
	"bytes"
	"io"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const stderrLimit = 4 << 10

type commandAddr string

func (a commandAddr) Network() string { return "proxy" }

func (a commandAddr) String() string { return string(a) }

type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.buf = append(t.buf, p...)
	if len(t.buf) > stderrLimit {
		t.buf = t.buf[len(t.buf)-stderrLimit:]
	}

	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return strings.TrimSpace(string(bytes.ToValidUTF8(t.buf, nil)))
}

type commandConn struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.ReadCloser
	stderr *tail
	addr   commandAddr
	once   sync.Once
}

func proxyConn(command, address string) (*commandConn, error) {
	shell, flag := "/bin/sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	}

	cmd := exec.Command(shell, flag, command)
	processGroup(cmd)

	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}

	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	c := &commandConn{cmd: cmd, in: in, out: out, stderr: &tail{}, addr: commandAddr(address)}
	cmd.Stderr = c.stderr

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	return c, nil
}

func (c *commandConn) Read(p []byte) (int, error) { return c.out.Read(p) }

func (c *commandConn) Write(p []byte) (int, error) { return c.in.Write(p) }

func (c *commandConn) Close() error {
	c.once.Do(func() {
		c.in.Close()
		stopGroup(c.cmd)
		c.cmd.Wait()
	})

	return nil
}

func (c *commandConn) LocalAddr() net.Addr { return commandAddr("proxy command") }

func (c *commandConn) RemoteAddr() net.Addr { return c.addr }

func (c *commandConn) SetDeadline(time.Time) error { return nil }

func (c *commandConn) SetReadDeadline(time.Time) error { return nil }

func (c *commandConn) SetWriteDeadline(time.Time) error { return nil }
