//go:build !windows

package sshconn

import (
	"errors"
	"io"
	"net"
	"os"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func openAgent() (io.ReadWriteCloser, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, errNoAgent
	}

	return net.Dial("unix", sock)
}

func forwardAgent(client *ssh.Client) (io.Closer, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, errNoAgent
	}

	return nil, agent.ForwardToRemote(client, sock)
}

var errNoAgent = errors.New("sshconn: no SSH agent")
