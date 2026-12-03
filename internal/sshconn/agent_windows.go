package sshconn

import (
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const (
	agentPipe = `\\.\pipe\openssh-ssh-agent`
	pipeBusy  = syscall.Errno(231)
)

var errNoAgent = errors.New("sshconn: no SSH agent")

func openAgent() (io.ReadWriteCloser, error) {
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.Dial("unix", sock); err == nil {
			return conn, nil
		}
	}

	for attempt := 0; ; attempt++ {
		pipe, err := os.OpenFile(agentPipe, os.O_RDWR, 0)
		if err == nil {
			return pipe, nil
		}

		if errors.Is(err, os.ErrNotExist) {
			return nil, errNoAgent
		}

		if !errors.Is(err, pipeBusy) || attempt == 20 {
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
