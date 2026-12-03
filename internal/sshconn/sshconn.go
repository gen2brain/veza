// Package sshconn opens SSH connections and interactive shells.
package sshconn

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const passwordTries = 3

// Config describes one connection.
type Config struct {
	Host string
	Port int
	User string

	// ForwardX11 lets programs on the remote host open windows on the local X display.
	ForwardX11 bool
	// ForwardAgent lets programs on the remote host use the local SSH agent through the connection.
	ForwardAgent bool
	// Agent uses the keys of the running SSH agent.
	Agent bool
	// Keys are private key files.
	Keys []string
	// Passphrase is asked for an encrypted private key file.
	Passphrase func(file string) ([]byte, error)
	// Password is asked when the server wants a password.
	Password func() (string, error)
	// Challenge answers keyboard-interactive questions.
	Challenge func(name, instruction string, questions []string, echos []bool) ([]string, error)
	// Banner receives the text the server shows before authentication.
	Banner func(text string)
	// HostKeys checks the key of the server.
	HostKeys *HostKeys
	// Via is an open connection to dial through.
	Via *Client
	// Legacy also offers the old key exchanges, ciphers, MACs and host key types that old devices need.
	Legacy bool
}

// UnreachableError is returned when the server could not be reached at all.
type UnreachableError struct{ Err error }

func (e *UnreachableError) Error() string { return e.Err.Error() }

func (e *UnreachableError) Unwrap() error { return e.Err }

// Unreachable reports if err says the server could not be reached, as opposed to refusing the login.
func Unreachable(err error) bool {
	var e *UnreachableError

	return errors.As(err, &e)
}

// Client is an open connection.
type Client struct {
	*ssh.Client

	agent   net.Conn
	forward bool

	wantX11   bool
	x11       *x11
	x11Screen uint32
	x11Setup  func() (*x11, uint32, error)
	// X11Error receives the reason when X11 forwarding could not be set up; the shell still starts.
	X11Error func(err error)
}

func (c *Config) address() string {
	port := c.Port
	if port == 0 {
		port = 22
	}

	return net.JoinHostPort(c.Host, strconv.Itoa(port))
}

func (c *Config) signers(agentConn *net.Conn) func() ([]ssh.Signer, error) {
	return func() ([]ssh.Signer, error) {
		var out []ssh.Signer

		if sock := os.Getenv("SSH_AUTH_SOCK"); c.Agent && sock != "" {
			if conn, err := net.Dial("unix", sock); err == nil {
				*agentConn = conn

				if list, err := agent.NewClient(conn).Signers(); err == nil {
					out = append(out, list...)
				}
			}
		}

		for _, file := range c.Keys {
			signer, err := c.load(file)
			if err != nil {
				return nil, err
			}

			out = append(out, signer)
		}

		return out, nil
	}
}

const passphraseTries = 3

func (c *Config) load(file string) (ssh.Signer, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	signer, err := ssh.ParsePrivateKey(data)

	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if c.Passphrase == nil {
			return nil, fmt.Errorf("sshconn: %s needs a passphrase", file)
		}

		for try := 0; ; try++ {
			phrase, err := c.Passphrase(file)
			if err != nil {
				return nil, err
			}

			signer, err = ssh.ParsePrivateKeyWithPassphrase(data, phrase)
			if errors.Is(err, x509.IncorrectPasswordError) && try+1 < passphraseTries {
				continue
			}

			if err != nil {
				return nil, fmt.Errorf("sshconn: %s: %w", file, err)
			}

			return signer, nil
		}
	}

	if err != nil {
		return nil, fmt.Errorf("sshconn: %s: %w", file, err)
	}

	return signer, nil
}

// Dial connects and authenticates.
func Dial(ctx context.Context, cfg *Config) (*Client, error) {
	if cfg.HostKeys == nil {
		return nil, errors.New("sshconn: no host key check configured")
	}

	address := cfg.address()

	var (
		conn net.Conn
		err  error
	)

	if cfg.Via != nil {
		conn, err = cfg.Via.DialContext(ctx, "tcp", address)
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}

	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, &UnreachableError{err}
	}

	client := &Client{}

	config := &ssh.ClientConfig{
		User:              cfg.User,
		HostKeyCallback:   cfg.HostKeys.check,
		HostKeyAlgorithms: cfg.HostKeys.algorithms(address, conn.RemoteAddr()),
	}

	if cfg.Legacy {
		modern, old := ssh.SupportedAlgorithms(), ssh.InsecureAlgorithms()
		config.KeyExchanges = append(modern.KeyExchanges, old.KeyExchanges...)
		config.Ciphers = append(modern.Ciphers, old.Ciphers...)
		config.MACs = append(modern.MACs, old.MACs...)

		if config.HostKeyAlgorithms == nil {
			config.HostKeyAlgorithms = append(modern.HostKeys, old.HostKeys...)
		}
	}

	if cfg.Banner != nil {
		config.BannerCallback = func(text string) error {
			cfg.Banner(text)

			return nil
		}
	}

	if cfg.Agent || len(cfg.Keys) > 0 {
		config.Auth = append(config.Auth, ssh.PublicKeysCallback(cfg.signers(&client.agent)))
	}

	if cfg.Challenge != nil {
		config.Auth = append(config.Auth, ssh.RetryableAuthMethod(ssh.KeyboardInteractive(cfg.Challenge), passwordTries))
	}

	if cfg.Password != nil {
		config.Auth = append(config.Auth, ssh.RetryableAuthMethod(ssh.PasswordCallback(cfg.Password), passwordTries))
	}

	done := make(chan struct{})

	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()

	c, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	close(done)

	if err != nil {
		conn.Close()

		if client.agent != nil {
			client.agent.Close()
		}

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, err
	}

	client.Client = ssh.NewClient(c, chans, reqs)

	client.wantX11, client.x11Setup = cfg.ForwardX11, localX11

	if sock := os.Getenv("SSH_AUTH_SOCK"); cfg.ForwardAgent && sock != "" {
		if err := agent.ForwardToRemote(client.Client, sock); err != nil {
			client.Close()

			return nil, fmt.Errorf("sshconn: agent forwarding: %w", err)
		}

		client.forward = true
	}

	return client, nil
}

// Close ends the connection.
func (c *Client) Close() error {
	if c.agent != nil {
		c.agent.Close()
	}

	return c.Client.Close()
}

// Shell is an interactive shell on a pseudo terminal.
type Shell struct {
	session *ssh.Session
	stdin   io.WriteCloser
	output  *io.PipeReader

	once sync.Once
	done chan struct{}
	err  error
}

// Shell starts the login shell of the user on a terminal of the given type and size.
func (c *Client) Shell(term string, cols, rows int) (*Shell, error) {
	session, err := c.NewSession()
	if err != nil {
		return nil, err
	}

	if c.forward {
		if err := agent.RequestAgentForwarding(session); err != nil {
			session.Close()

			return nil, fmt.Errorf("sshconn: agent forwarding: %w", err)
		}
	}

	if c.wantX11 {
		if err := c.forwardX11(session); err != nil && c.X11Error != nil {
			c.X11Error(err)
		}
	}

	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400}
	if err := session.RequestPty(term, rows, cols, modes); err != nil {
		session.Close()

		return nil, err
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		session.Close()

		return nil, err
	}

	output, writer := io.Pipe()
	session.Stdout = writer
	session.Stderr = writer

	if err := session.Shell(); err != nil {
		session.Close()

		return nil, err
	}

	s := &Shell{session: session, stdin: stdin, output: output, done: make(chan struct{})}

	go func() {
		s.err = session.Wait()
		writer.Close()
		close(s.done)
	}()

	return s, nil
}

// Read returns output of the shell; io.EOF when it has ended.
func (s *Shell) Read(p []byte) (int, error) { return s.output.Read(p) }

// Write sends input to the shell.
func (s *Shell) Write(p []byte) (int, error) { return s.stdin.Write(p) }

// Resize tells the shell the new size of the terminal.
func (s *Shell) Resize(cols, rows int) error { return s.session.WindowChange(rows, cols) }

// Wait blocks until the shell ends and returns its exit error.
func (s *Shell) Wait() error {
	<-s.done

	return s.err
}

// Dropped reports if the connection was lost and the shell did not exit by itself; call it after Read returned io.EOF.
func (s *Shell) Dropped() bool {
	var exit *ssh.ExitError

	return s.Wait() != nil && !errors.As(s.err, &exit)
}

// Close ends the shell.
func (s *Shell) Close() error {
	s.once.Do(func() {
		s.session.Close()
		s.output.Close()
	})

	return nil
}

// Keepalive sends a request every interval until the context ends or the connection fails.
func (c *Client) Keepalive(ctx context.Context, interval time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); err != nil {
				return err
			}
		}
	}
}

// Files opens the file transfer subsystem of the connection.
func (c *Client) Files() (*sftp.Client, error) {
	return sftp.NewClient(c.Client)
}
