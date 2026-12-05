package sshconn

import (
	"bytes"
	"context"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gen2brain/veza/internal/proc"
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
	stop   context.CancelFunc
	in     io.WriteCloser
	out    io.ReadCloser
	stderr *tail
	addr   commandAddr
	once   sync.Once
}

func proxyConn(command, address string) (*commandConn, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := proc.Shell(ctx, command)

	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()

		return nil, err
	}

	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()

		return nil, err
	}

	c := &commandConn{cmd: cmd, stop: cancel, in: in, out: out, stderr: &tail{}, addr: commandAddr(address)}
	cmd.Stderr = c.stderr

	if err := cmd.Start(); err != nil {
		cancel()

		return nil, err
	}

	return c, nil
}

func (c *commandConn) Read(p []byte) (int, error) { return c.out.Read(p) }

func (c *commandConn) Write(p []byte) (int, error) { return c.in.Write(p) }

func (c *commandConn) Close() error {
	c.once.Do(func() {
		c.in.Close()
		c.stop()
		c.cmd.Wait()
	})

	return nil
}

func (c *commandConn) LocalAddr() net.Addr { return commandAddr("proxy command") }

func (c *commandConn) RemoteAddr() net.Addr { return c.addr }

func (c *commandConn) SetDeadline(time.Time) error { return nil }

func (c *commandConn) SetReadDeadline(time.Time) error { return nil }

func (c *commandConn) SetWriteDeadline(time.Time) error { return nil }
