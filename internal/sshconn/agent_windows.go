package sshconn

import (
	"errors"
	"io"
	"net"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/sys/windows"
)

const agentPipe = `\\.\pipe\openssh-ssh-agent`

var errNoAgent = errors.New("sshconn: no SSH agent")

type pipe struct {
	handle windows.Handle
}

func (p *pipe) transfer(start func(o *windows.Overlapped) error) (int, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}

	defer windows.CloseHandle(event)

	o := &windows.Overlapped{HEvent: event}

	if err := start(o); err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		return 0, err
	}

	var n uint32

	err = windows.GetOverlappedResult(p.handle, o, &n, true)

	return int(n), err
}

func (p *pipe) Read(b []byte) (int, error) {
	n, err := p.transfer(func(o *windows.Overlapped) error { return windows.ReadFile(p.handle, b, nil, o) })
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
		return n, io.EOF
	}

	return n, err
}

func (p *pipe) Write(b []byte) (int, error) {
	return p.transfer(func(o *windows.Overlapped) error { return windows.WriteFile(p.handle, b, nil, o) })
}

func (p *pipe) Close() error {
	windows.CancelIoEx(p.handle, nil)

	return windows.CloseHandle(p.handle)
}

func openAgent() (io.ReadWriteCloser, error) {
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.Dial("unix", sock); err == nil {
			return conn, nil
		}
	}

	name, err := windows.UTF16PtrFromString(agentPipe)
	if err != nil {
		return nil, err
	}

	for attempt := 0; ; attempt++ {
		handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			return &pipe{handle: handle}, nil
		}

		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil, errNoAgent
		}

		if !errors.Is(err, windows.ERROR_PIPE_BUSY) || attempt == 20 {
			return nil, err
		}

		time.Sleep(50 * time.Millisecond)
	}
}

func forwardAgent(client *ssh.Client) (io.Closer, error) {
	conn, err := openAgent()
	if err != nil {
		return nil, err
	}

	if err := agent.ForwardToAgent(client, agent.NewClient(conn)); err != nil {
		conn.Close()

		return nil, err
	}

	return conn, nil
}
