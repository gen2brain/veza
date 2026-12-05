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
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const (
	passwordTries   = 3
	keepaliveMissed = 3
)

var errNoReply = errors.New("sshconn: the server stopped answering")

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
	// Proxy is a command whose standard input and output carry the connection, like ProxyCommand of ssh.
	Proxy string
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

	agent   io.Closer
	relay   io.Closer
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

func (c *Config) signers(agentConn *io.Closer, failed *[]error) func() ([]ssh.Signer, error) {
	return func() ([]ssh.Signer, error) {
		var out []ssh.Signer

		if c.Agent {
			if conn, err := openAgent(); err == nil {
				*agentConn = conn

				if list, err := agent.NewClient(conn).Signers(); err == nil {
					out = append(out, list...)
				}
			}
		}

		for _, file := range c.Keys {
			signer, err := c.load(file)
			if err != nil {
				*failed = append(*failed, err)

				continue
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

	if _, ok := errors.AsType[*ssh.PassphraseMissingError](err); ok {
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

	var proxy *commandConn

	switch {
	case cfg.Via != nil:
		conn, err = cfg.Via.DialContext(ctx, "tcp", address)
	case cfg.Proxy != "":
		if proxy, err = proxyConn(cfg.Proxy, address); err == nil {
			conn = proxy
		}
	default:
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

	var keyErrs []error

	if cfg.Agent || len(cfg.Keys) > 0 {
		config.Auth = append(config.Auth, ssh.PublicKeysCallback(cfg.signers(&client.agent, &keyErrs)))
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

		if proxy != nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			if text := proxy.stderr.String(); text != "" {
				return nil, &UnreachableError{fmt.Errorf("sshconn: proxy command: %s", text)}
			}
		}

		return nil, errors.Join(append([]error{err}, keyErrs...)...)
	}

	client.Client = ssh.NewClient(c, chans, reqs)

	client.wantX11, client.x11Setup = cfg.ForwardX11, localX11

	if cfg.ForwardAgent {
		relay, err := forwardAgent(client.Client)

		switch {
		case err == nil:
			client.relay, client.forward = relay, true
		case !errors.Is(err, errNoAgent):
			client.Close()

			return nil, fmt.Errorf("sshconn: agent forwarding: %w", err)
		}
	}

	return client, nil
}

// Close ends the connection.
func (c *Client) Close() error {
	if c.agent != nil {
		c.agent.Close()
	}

	if c.relay != nil {
		c.relay.Close()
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

// Keepalive sends a request every interval and closes the connection when three intervals pass without a reply.
func (c *Client) Keepalive(ctx context.Context, interval time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}

		reply := make(chan error, 1)

		go func() {
			_, _, err := c.SendRequest("keepalive@openssh.com", true, nil)
			reply <- err
		}()

		select {
		case err := <-reply:
			if err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(keepaliveMissed * interval):
			c.Close()

			return errNoReply
		}
	}
}

// Files opens the file transfer subsystem of the connection.
func (c *Client) Files() (*sftp.Client, error) {
	return sftp.NewClient(c.Client)
}

func copyFile(dst io.Writer, src io.Reader, name string, done *int64, progress func(name string, done int64)) error {
	buf := make([]byte, 256<<10)

	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}

			*done += int64(n)

			if progress != nil {
				progress(name, *done)
			}
		}

		if err == io.EOF {
			return nil
		}

		if err != nil {
			return err
		}
	}
}

// LocalName reports if a name listed by the server is safe to use as a local file name.
func LocalName(name string) bool {
	return name != "." && name == filepath.Base(name) && filepath.IsLocal(name) && !strings.ContainsRune(name, '/')
}

// Download copies the remote file or folder to the local path; progress gets the file and the bytes of the whole transfer so far.
func Download(ctx context.Context, files *sftp.Client, remote, local string, progress func(name string, done int64)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	info, err := files.Stat(remote)
	if err != nil {
		return err
	}

	var done int64

	return download(ctx, files, remote, local, info, &done, progress)
}

func download(ctx context.Context, files *sftp.Client, remote, local string, info os.FileInfo, done *int64, progress func(name string, done int64)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	info, err := followFile(files, remote, info)
	if err != nil || info == nil {
		return err
	}

	if !info.IsDir() {
		return downloadFile(ctx, files, remote, local, info, done, progress)
	}

	if err := os.MkdirAll(local, info.Mode().Perm()|0o700); err != nil {
		return err
	}

	list, err := listDir(files, remote)
	if err != nil {
		return err
	}

	for _, e := range list {
		if err := download(ctx, files, path.Join(remote, e.Name()), filepath.Join(local, e.Name()), e, done, progress); err != nil {
			return err
		}
	}

	return nil
}

func downloadFile(ctx context.Context, files *sftp.Client, remote, local string, info os.FileInfo, done *int64, progress func(name string, done int64)) error {
	src, err := files.Open(remote)
	if err != nil {
		return err
	}

	defer src.Close()

	dst, err := os.CreateTemp(filepath.Dir(local), "."+filepath.Base(local)+".*.part")
	if err != nil {
		return err
	}

	err = copyFile(dst, readerFunc(func(p []byte) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		return src.Read(p)
	}), path.Base(remote), done, progress)

	if err == nil {
		err = dst.Chmod(info.Mode().Perm()&0o755 | 0o600)
	}

	if cerr := dst.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Rename(dst.Name(), local)
	}

	if err != nil {
		os.Remove(dst.Name())
	}

	return err
}

func followFile(files *sftp.Client, remote string, info os.FileInfo) (os.FileInfo, error) {
	if info.Mode()&os.ModeSymlink == 0 {
		return info, nil
	}

	target, err := files.Stat(remote)
	if err != nil || target.IsDir() {
		return nil, err
	}

	return target, nil
}

func listDir(files *sftp.Client, remote string) ([]os.FileInfo, error) {
	list, err := files.ReadDir(remote)
	if err != nil {
		return nil, err
	}

	for _, e := range list {
		if !LocalName(e.Name()) {
			return nil, fmt.Errorf("sshconn: the server listed the unsafe name %q in %s", e.Name(), remote)
		}
	}

	return list, nil
}

// Upload copies the local file or folder to the remote path; progress gets the file and the bytes of the whole transfer so far.
func Upload(ctx context.Context, files *sftp.Client, local, remote string, progress func(name string, done int64)) error {
	var done int64

	return upload(ctx, files, local, remote, &done, progress)
}

func upload(ctx context.Context, files *sftp.Client, local, remote string, done *int64, progress func(name string, done int64)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	info, err := os.Stat(local)
	if err != nil {
		return err
	}

	if !info.IsDir() {
		return uploadFile(ctx, files, local, remote, info, done, progress)
	}

	if err := files.MkdirAll(remote); err != nil {
		return err
	}

	list, err := os.ReadDir(local)
	if err != nil {
		return err
	}

	for _, e := range list {
		if err := upload(ctx, files, filepath.Join(local, e.Name()), path.Join(remote, e.Name()), done, progress); err != nil {
			return err
		}
	}

	return nil
}

func uploadFile(ctx context.Context, files *sftp.Client, local, remote string, info os.FileInfo, done *int64, progress func(name string, done int64)) error {
	src, err := os.Open(local)
	if err != nil {
		return err
	}

	defer src.Close()

	part := path.Join(path.Dir(remote), "."+path.Base(remote)+".part")

	dst, err := files.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}

	err = copyFile(dst, readerFunc(func(p []byte) (int, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		return src.Read(p)
	}), filepath.Base(local), done, progress)

	if cerr := dst.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = files.Chmod(part, info.Mode().Perm())
	}

	if err == nil {
		err = replace(files, part, remote)
	}

	if err != nil {
		files.Remove(part)
	}

	return err
}

func replace(files *sftp.Client, from, to string) error {
	if _, ok := files.HasExtension("posix-rename@openssh.com"); ok {
		return files.PosixRename(from, to)
	}

	if err := files.Remove(to); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return files.Rename(from, to)
}

// RemoteSize returns the bytes of the remote file, or of everything in the remote folder.
func RemoteSize(ctx context.Context, files *sftp.Client, remote string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	info, err := files.Stat(remote)
	if err != nil {
		return 0, err
	}

	return remoteSize(ctx, files, remote, info)
}

func remoteSize(ctx context.Context, files *sftp.Client, remote string, info os.FileInfo) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	info, err := followFile(files, remote, info)
	if err != nil || info == nil {
		return 0, err
	}

	if !info.IsDir() {
		return info.Size(), nil
	}

	list, err := listDir(files, remote)
	if err != nil {
		return 0, err
	}

	var total int64

	for _, e := range list {
		n, err := remoteSize(ctx, files, path.Join(remote, e.Name()), e)
		if err != nil {
			return 0, err
		}

		total += n
	}

	return total, nil
}

// LocalSize returns the bytes of the local file, or of everything in the local folder.
func LocalSize(local string) (int64, error) {
	info, err := os.Stat(local)
	if err != nil {
		return 0, err
	}

	if !info.IsDir() {
		return info.Size(), nil
	}

	list, err := os.ReadDir(local)
	if err != nil {
		return 0, err
	}

	var total int64

	for _, e := range list {
		n, err := LocalSize(filepath.Join(local, e.Name()))
		if err != nil {
			return 0, err
		}

		total += n
	}

	return total, nil
}

// Remove deletes the remote file or the folder with everything in it.
func Remove(ctx context.Context, files *sftp.Client, remote string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	info, err := files.Lstat(remote)
	if err != nil {
		return err
	}

	if !info.IsDir() {
		return files.Remove(remote)
	}

	list, err := files.ReadDir(remote)
	if err != nil {
		return err
	}

	for _, e := range list {
		if err := Remove(ctx, files, path.Join(remote, e.Name())); err != nil {
			return err
		}
	}

	return files.RemoveDirectory(remote)
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
