package sshconn

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

type server struct {
	listener net.Listener
	hostKey  ssh.Signer
	userKey  ssh.PublicKey
	requests atomic.Int32
	legacy   atomic.Bool
	mute     atomic.Bool

	mu        sync.Mutex
	started   []string
	listeners map[uint32]net.Listener
}

func newKey(t *testing.T) (ssh.Signer, ed25519.PrivateKey) {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}

	return signer, private
}

func startServer(t *testing.T, userKey ssh.PublicKey) *server {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	hostKey, _ := newKey(t)
	s := &server{listener: listener, hostKey: hostKey, userKey: userKey}

	t.Cleanup(func() { listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			go s.serve(conn)
		}
	}()

	return s
}

func (s *server) config() *ssh.ServerConfig {
	config := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if meta.User() == "user" && string(password) == "secret" {
				return nil, nil
			}

			return nil, errors.New("wrong password")
		},
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if s.userKey != nil && meta.User() == "user" && string(key.Marshal()) == string(s.userKey.Marshal()) {
				return nil, nil
			}

			return nil, errors.New("unknown key")
		},
		KeyboardInteractiveCallback: func(meta ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := ask("", "test", []string{"Code: "}, []bool{true})
			if err != nil || len(answers) != 1 || answers[0] != "1234" || meta.User() != "token" {
				return nil, errors.New("wrong code")
			}

			return nil, nil
		},
		BannerCallback: func(ssh.ConnMetadata) string { return "welcome to the test server\n" },
	}
	config.AddHostKey(s.hostKey)

	if s.legacy.Load() {
		config.KeyExchanges = []string{ssh.InsecureKeyExchangeDH1SHA1}
		config.Ciphers = []string{ssh.InsecureCipherAES128CBC}
		config.MACs = []string{ssh.HMACSHA1}
	}

	return config
}

func (s *server) serve(conn net.Conn) {
	defer conn.Close()

	sc, chans, reqs, err := ssh.NewServerConn(conn, s.config())
	if err != nil {
		return
	}
	defer sc.Close()

	go func() {
		for r := range reqs {
			s.requests.Add(1)

			if r.Type == "tcpip-forward" {
				s.listen(sc, r)

				continue
			}

			if r.Type == "cancel-tcpip-forward" {
				var which struct {
					Host string
					Port uint32
				}

				ssh.Unmarshal(r.Payload, &which)

				s.mu.Lock()
				l := s.listeners[which.Port]
				delete(s.listeners, which.Port)
				s.mu.Unlock()

				if l != nil {
					l.Close()
				}

				r.Reply(l != nil, nil)

				continue
			}

			if r.WantReply && !s.mute.Load() {
				r.Reply(true, nil)
			}
		}
	}()

	for ch := range chans {
		if ch.ChannelType() == "direct-tcpip" {
			if s.mute.Load() {
				continue
			}

			go s.forward(ch)

			continue
		}

		if ch.ChannelType() != "session" {
			ch.Reject(ssh.UnknownChannelType, "no")

			continue
		}

		channel, requests, err := ch.Accept()
		if err != nil {
			return
		}

		go s.session(sc, channel, requests)
	}
}

func (s *server) listen(sc *ssh.ServerConn, r *ssh.Request) {
	var want struct {
		Host string
		Port uint32
	}

	if err := ssh.Unmarshal(r.Payload, &want); err != nil {
		r.Reply(false, nil)

		return
	}

	l, err := net.Listen("tcp", net.JoinHostPort(want.Host, fmt.Sprint(want.Port)))
	if err != nil {
		r.Reply(false, nil)

		return
	}

	port := uint32(l.Addr().(*net.TCPAddr).Port)

	s.mu.Lock()
	if s.listeners == nil {
		s.listeners = map[uint32]net.Listener{}
	}

	s.listeners[port] = l
	s.mu.Unlock()

	r.Reply(true, ssh.Marshal(struct{ Port uint32 }{port}))

	go func() {
		sc.Wait()
		l.Close()
	}()

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}

			go func() {
				defer conn.Close()

				payload := ssh.Marshal(struct {
					Host       string
					Port       uint32
					OriginHost string
					OriginPort uint32
				}{want.Host, port, "127.0.0.1", 1})

				channel, requests, err := sc.OpenChannel("forwarded-tcpip", payload)
				if err != nil {
					return
				}
				defer channel.Close()

				go ssh.DiscardRequests(requests)
				go io.Copy(channel, conn)
				io.Copy(conn, channel)
			}()
		}
	}()
}

func (s *server) forward(ch ssh.NewChannel) {
	var target struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}

	if err := ssh.Unmarshal(ch.ExtraData(), &target); err != nil {
		ch.Reject(ssh.ConnectionFailed, "bad request")

		return
	}

	out, err := net.Dial("tcp", net.JoinHostPort(target.Host, fmt.Sprint(target.Port)))
	if err != nil {
		ch.Reject(ssh.ConnectionFailed, err.Error())

		return
	}
	defer out.Close()

	channel, requests, err := ch.Accept()
	if err != nil {
		return
	}
	defer channel.Close()

	go ssh.DiscardRequests(requests)

	s.mu.Lock()
	s.started = append(s.started, fmt.Sprintf("forward %s:%d", target.Host, target.Port))
	s.mu.Unlock()

	go io.Copy(out, channel)
	io.Copy(channel, out)
}

func (s *server) session(sc *ssh.ServerConn, channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()

	for r := range requests {
		switch r.Type {
		case "pty-req":
			n := binary.BigEndian.Uint32(r.Payload)
			term := string(r.Payload[4 : 4+n])
			cols := binary.BigEndian.Uint32(r.Payload[4+n:])
			rows := binary.BigEndian.Uint32(r.Payload[8+n:])

			s.mu.Lock()
			s.started = append(s.started, fmt.Sprintf("%s %dx%d", term, cols, rows))
			s.mu.Unlock()

			r.Reply(true, nil)
		case "x11-req":
			var want struct {
				Single   bool
				Protocol string
				Cookie   string
				Screen   uint32
			}

			ssh.Unmarshal(r.Payload, &want)
			r.Reply(true, nil)

			go func() {
				back, backRequests, err := sc.OpenChannel("x11", ssh.Marshal(&struct {
					Host string
					Port uint32
				}{"127.0.0.1", 1}))
				if err != nil {
					return
				}

				defer back.Close()

				go ssh.DiscardRequests(backRequests)

				cookie, _ := hex.DecodeString(want.Cookie)
				setup := []byte{'l', 0, 11, 0, 0, 0, byte(len(want.Protocol)), 0, byte(len(cookie)), 0, 0, 0}
				setup = append(setup, want.Protocol+"\x00\x00"...)
				setup = append(setup, cookie...)
				back.Write(setup)
				back.Write([]byte("draw"))

				reply := make([]byte, 5)
				io.ReadFull(back, reply)

				s.mu.Lock()
				s.started = append(s.started, fmt.Sprintf("x11 screen %d said %s", want.Screen, reply))
				s.mu.Unlock()
			}()
		case "auth-agent-req@openssh.com":
			r.Reply(true, nil)

			go func() {
				back, backRequests, err := sc.OpenChannel("auth-agent@openssh.com", nil)
				if err != nil {
					return
				}

				defer back.Close()

				go ssh.DiscardRequests(backRequests)

				keys, _ := agent.NewClient(back).List()

				s.mu.Lock()
				s.started = append(s.started, fmt.Sprintf("agent with %d keys", len(keys)))
				s.mu.Unlock()
			}()
		case "window-change":
			fmt.Fprintf(channel, "size %dx%d\r\n", binary.BigEndian.Uint32(r.Payload), binary.BigEndian.Uint32(r.Payload[4:]))
		case "shell":
			r.Reply(true, nil)

			go func() {
				fmt.Fprint(channel, "ready\r\n")
				fmt.Fprint(channel.Stderr(), "on stderr\r\n")

				lines := bufio.NewScanner(channel)
				for lines.Scan() {
					if lines.Text() == "exit" {
						channel.SendRequest("exit-status", false, []byte{0, 0, 0, 3})
						channel.Close()

						return
					}

					fmt.Fprintf(channel, "echo %s\r\n", lines.Text())
				}
			}()
		case "subsystem":
			if string(r.Payload[4:]) != "sftp" {
				r.Reply(false, nil)

				continue
			}

			r.Reply(true, nil)

			go func() {
				if files, err := sftp.NewServer(channel); err == nil {
					files.Serve()
				}

				channel.Close()
			}()
		default:
			if r.WantReply {
				r.Reply(false, nil)
			}
		}
	}
}

func (s *server) config2(t *testing.T) (*Config, *HostKeys, *int) {
	t.Helper()

	host, port, _ := net.SplitHostPort(s.listener.Addr().String())

	asked := 0
	keys := &HostKeys{
		Path:    filepath.Join(t.TempDir(), "sub", "known_hosts"),
		Unknown: func(string, ssh.PublicKey) bool { asked++; return true },
	}

	cfg := &Config{Host: host, User: "user", HostKeys: keys}
	fmt.Sscan(port, &cfg.Port)

	return cfg, keys, &asked
}

func dial(t *testing.T, cfg *Config) *Client {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { c.Close() })

	return c
}

func until(t *testing.T, r *bufio.Reader, want string) string {
	t.Helper()

	var seen strings.Builder

	for !strings.Contains(seen.String(), want) {
		line, err := r.ReadString('\n')
		seen.WriteString(line)

		if err != nil {
			t.Fatalf("waiting for %q: %v, got %q", want, err, seen.String())
		}
	}

	return seen.String()
}

func TestPasswordShell(t *testing.T) {
	s := startServer(t, nil)
	cfg, _, asked := s.config2(t)

	tries := 0
	cfg.Password = func() (string, error) {
		tries++
		if tries == 1 {
			return "wrong", nil
		}

		return "secret", nil
	}

	var banner string
	cfg.Banner = func(text string) { banner += text }

	c := dial(t, cfg)

	if tries != 2 || *asked != 1 || !strings.Contains(banner, "welcome") {
		t.Errorf("password asked %d times, host key asked %d times, banner %q", tries, *asked, banner)
	}

	shell, err := c.Shell("xterm-256color", 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Close()

	r := bufio.NewReader(shell)

	if got := until(t, r, "\n"); !strings.Contains(got, "ready") {
		until(t, r, "ready")
	} else {
		until(t, r, "on stderr")
	}

	fmt.Fprint(shell, "hello\n")
	until(t, r, "echo hello")

	if err := shell.Resize(132, 43); err != nil {
		t.Fatal(err)
	}

	until(t, r, "size 132x43")

	fmt.Fprint(shell, "exit\n")

	var status *ssh.ExitError
	if err := shell.Wait(); !errors.As(err, &status) || status.ExitStatus() != 3 {
		t.Errorf("exit: %v", err)
	}

	if _, err := r.ReadString('\n'); err != io.EOF {
		t.Errorf("after the end: %v", err)
	}

	if shell.Dropped() {
		t.Error("an exit counts as a dropped connection")
	}

	lost, err := c.Shell("vt100", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer lost.Close()

	until(t, bufio.NewReader(lost), "ready")

	go io.Copy(io.Discard, lost)

	c.Client.Close()

	if !lost.Dropped() {
		t.Error("a closed connection does not count as dropped")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.started) != 2 || s.started[0] != "xterm-256color 100x30" || s.started[1] != "vt100 80x24" {
		t.Errorf("pty requests: %v", s.started)
	}
}

func TestWrongPassword(t *testing.T) {
	s := startServer(t, nil)
	cfg, _, _ := s.config2(t)

	tries := 0
	cfg.Password = func() (string, error) { tries++; return "wrong", nil }

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := Dial(ctx, cfg)
	if err == nil {
		c.Close()
		t.Fatal("connected with a wrong password")
	}

	if Unreachable(err) {
		t.Error("a refused login counts as unreachable")
	}

	gone := *cfg
	gone.Port = 1

	if _, err := Dial(ctx, &gone); !Unreachable(err) {
		t.Errorf("a closed port: %v", err)
	}

	if tries != passwordTries {
		t.Errorf("asked %d times", tries)
	}
}

func TestKeyFile(t *testing.T) {
	signer, private := newKey(t)
	s := startServer(t, signer.PublicKey())
	cfg, _, _ := s.config2(t)

	dir := t.TempDir()

	plain, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}

	locked, err := ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("phrase"))
	if err != nil {
		t.Fatal(err)
	}

	os.WriteFile(filepath.Join(dir, "plain"), pem.EncodeToMemory(plain), 0o600)
	os.WriteFile(filepath.Join(dir, "locked"), pem.EncodeToMemory(locked), 0o600)

	cfg.Keys = []string{filepath.Join(dir, "plain")}
	dial(t, cfg)

	asked := ""
	cfg.Keys = []string{filepath.Join(dir, "locked")}
	cfg.Passphrase = func(file string) ([]byte, error) { asked = file; return []byte("phrase"), nil }
	dial(t, cfg)

	if asked != cfg.Keys[0] {
		t.Errorf("passphrase asked for %q", asked)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tries := 0
	cfg.Passphrase = func(string) ([]byte, error) {
		tries++
		if tries < 3 {
			return []byte("other"), nil
		}

		return []byte("phrase"), nil
	}

	if c, err := Dial(ctx, cfg); err != nil || tries != 3 {
		t.Errorf("right passphrase on the third try: %v after %d", err, tries)
	} else {
		c.Close()
	}

	cfg.Passphrase = func(string) ([]byte, error) { return []byte("other"), nil }
	if c, err := Dial(ctx, cfg); err == nil {
		c.Close()
		t.Error("connected with a wrong passphrase")
	}

	cfg.Keys = []string{filepath.Join(dir, "missing")}
	if c, err := Dial(ctx, cfg); err == nil || !errors.Is(err, os.ErrNotExist) {
		if c != nil {
			c.Close()
		}

		t.Errorf("a missing key file: %v", err)
	}

	cfg.Keys = []string{filepath.Join(dir, "missing"), filepath.Join(dir, "plain")}
	if c, err := Dial(ctx, cfg); err != nil {
		t.Errorf("a missing key file before a good one: %v", err)
	} else {
		c.Close()
	}
}

func TestChallenge(t *testing.T) {
	s := startServer(t, nil)
	cfg, _, _ := s.config2(t)
	cfg.User = "token"

	var question string
	cfg.Challenge = func(_, _ string, questions []string, _ []bool) ([]string, error) {
		if len(questions) == 0 {
			return nil, nil
		}

		question = questions[0]

		return []string{"1234"}, nil
	}

	dial(t, cfg)

	if question != "Code: " {
		t.Errorf("question %q", question)
	}
}

func TestHostKeys(t *testing.T) {
	s := startServer(t, nil)
	cfg, keys, asked := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }

	keys.Unknown = func(string, ssh.PublicKey) bool { *asked++; return false }

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := Dial(ctx, cfg); !errors.Is(err, ErrHostKeyRejected) {
		t.Fatalf("rejected key: %v", err)
	}

	if _, err := os.Stat(keys.Path); err == nil {
		t.Error("a rejected key was written")
	}

	keys.Unknown = func(string, ssh.PublicKey) bool { *asked++; return true }
	dial(t, cfg)
	dial(t, cfg)

	if *asked != 2 {
		t.Errorf("asked %d times, want once rejected and once accepted", *asked)
	}

	data, _ := os.ReadFile(keys.Path)
	if info, _ := os.Stat(keys.Path); info == nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 || strings.Count(string(data), "\n") != 1 {
		t.Errorf("known_hosts: %q", data)
	}

	other := startServer(t, nil)
	otherHost, otherPort, _ := net.SplitHostPort(other.listener.Addr().String())
	line := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(otherHost, otherPort))}, s.hostKey.PublicKey())
	os.WriteFile(keys.Path, []byte(strings.TrimSuffix(string(data), "\n")+"\n"+line), 0o600)

	changedCfg := *cfg
	fmt.Sscan(otherPort, &changedCfg.Port)

	var changed *ChangedError
	if _, err := Dial(ctx, &changedCfg); !errors.As(err, &changed) || len(changed.Want) != 1 || changed.Want[0].Line != 2 {
		t.Errorf("changed key: %v", err)
	}

	if *asked != 2 {
		t.Errorf("a changed key was offered for acceptance")
	}

	if got := keys.algorithms(net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port)), s.listener.Addr()); len(got) != 1 || got[0] != ssh.KeyAlgoED25519 {
		t.Errorf("algorithms for a known host: %v", got)
	}

	if got := keys.algorithms("unknown.example:22", s.listener.Addr()); got != nil {
		t.Errorf("algorithms for an unknown host: %v", got)
	}
}

func TestCancelAndKeepalive(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	host, port, _ := net.SplitHostPort(silent.Addr().String())
	cfg := &Config{Host: host, User: "user", HostKeys: &HostKeys{Path: filepath.Join(t.TempDir(), "known_hosts")}}
	fmt.Sscan(port, &cfg.Port)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := Dial(ctx, cfg); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Errorf("silent server: %v after %v", err, time.Since(start))
	}

	s := startServer(t, nil)
	live, _, _ := s.config2(t)
	live.Password = func() (string, error) { return "secret", nil }
	c := dial(t, live)

	alive, stop := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer stop()

	if err := c.Keepalive(alive, 100*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("keepalive: %v", err)
	}

	if n := s.requests.Load(); n < 2 {
		t.Errorf("%d keepalive requests reached the server", n)
	}

	c.Close()

	if err := c.Keepalive(context.Background(), 20*time.Millisecond); err == nil {
		t.Error("keepalive on a closed connection gave no error")
	}

	c = dial(t, live)
	s.mute.Store(true)
	defer s.mute.Store(false)

	start = time.Now()
	if err := c.Keepalive(context.Background(), 50*time.Millisecond); err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("unanswered keepalives: %v after %v", err, time.Since(start))
	}

	if _, _, err := c.SendRequest("ping", true, nil); err == nil {
		t.Error("the connection stayed open after unanswered keepalives")
	}
}

func TestVia(t *testing.T) {
	first := startServer(t, nil)
	second := startServer(t, nil)

	jump, _, _ := first.config2(t)
	jump.Password = func() (string, error) { return "secret", nil }
	through := dial(t, jump)

	cfg, _, asked := second.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }
	cfg.Via = through
	c := dial(t, cfg)

	shell, err := c.Shell("vt100", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Close()

	r := bufio.NewReader(shell)
	until(t, r, "ready")
	fmt.Fprint(shell, "through\n")
	until(t, r, "echo through")

	first.mu.Lock()
	defer first.mu.Unlock()

	if len(first.started) != 1 || first.started[0] != fmt.Sprintf("forward %s:%d", cfg.Host, cfg.Port) || *asked != 1 {
		t.Errorf("first server saw %v, host key asked %d times", first.started, *asked)
	}

	closed := *cfg
	closed.Via = through
	through.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := Dial(ctx, &closed); err == nil {
		t.Error("dialed through a closed connection")
	}
}

func TestLegacy(t *testing.T) {
	s := startServer(t, nil)
	s.legacy.Store(true)

	cfg, _, _ := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if c, err := Dial(ctx, cfg); err == nil {
		c.Close()
		t.Fatal("connected to an old device without the legacy algorithms")
	}

	cfg.Legacy = true
	c := dial(t, cfg)

	shell, err := c.Shell("vt100", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Close()

	until(t, bufio.NewReader(shell), "ready")

	modern := startServer(t, nil)
	other, _, _ := modern.config2(t)
	other.Password = cfg.Password
	other.Legacy = true
	dial(t, other)
}

func echoServer(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { l.Close() })

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}

			go func() {
				defer conn.Close()

				lines := bufio.NewScanner(conn)
				for lines.Scan() {
					fmt.Fprintf(conn, "echo %s\n", lines.Text())
				}
			}()
		}
	}()

	return l.Addr().String()
}

func roundTrip(t *testing.T, conn net.Conn, word string) {
	t.Helper()

	conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "%s\n", word)

	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || line != "echo "+word+"\n" {
		t.Fatalf("%s: %q, %v", word, line, err)
	}
}

func TestForwardingClose(t *testing.T) {
	s := startServer(t, nil)
	cfg, _, _ := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }
	c := dial(t, cfg)

	f, err := c.Local(context.Background(), "127.0.0.1:0", "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}

	s.mute.Store(true)

	conn, err := net.Dial("tcp", f.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	time.Sleep(100 * time.Millisecond)

	closed := make(chan struct{})

	go func() {
		f.Close()
		close(closed)
	}()

	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Error("Close waited for a channel the server never answered")
	}
}

func TestForwarding(t *testing.T) {
	s := startServer(t, nil)
	cfg, _, _ := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }
	c := dial(t, cfg)

	target := echoServer(t)
	ctx := context.Background()

	local, err := c.Local(ctx, "127.0.0.1:0", target)
	if err != nil {
		t.Fatal(err)
	}

	conn, err := net.Dial("tcp", local.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	roundTrip(t, conn, "local")
	conn.Close()

	remote, err := c.Remote("127.0.0.1:0", target)
	if err != nil {
		t.Fatal(err)
	}

	conn, err = net.Dial("tcp", remote.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	roundTrip(t, conn, "remote")
	conn.Close()

	dynamic, err := c.Dynamic(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	host, port, _ := net.SplitHostPort(target)

	var number uint16
	fmt.Sscan(port, &number)

	for name, address := range map[string][]byte{
		"ipv4":   append([]byte{1}, net.ParseIP(host).To4()...),
		"domain": append([]byte{3, byte(len("localhost"))}, "localhost"...),
	} {
		conn, err = net.Dial("tcp", dynamic.Addr().String())
		if err != nil {
			t.Fatal(err)
		}

		conn.SetDeadline(time.Now().Add(5 * time.Second))
		conn.Write([]byte{5, 1, 0})

		reply := make([]byte, 2)
		if _, err := io.ReadFull(conn, reply); err != nil || reply[1] != 0 {
			t.Fatalf("%s greeting: %v, %v", name, reply, err)
		}

		request := append([]byte{5, 1, 0}, address...)
		conn.Write(binary.BigEndian.AppendUint16(request, number))

		answer := make([]byte, 10)
		if _, err := io.ReadFull(conn, answer); err != nil || answer[1] != 0 {
			t.Fatalf("%s connect: %v, %v", name, answer, err)
		}

		roundTrip(t, conn, name)
		conn.Close()
	}

	conn, err = net.Dial("tcp", dynamic.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	conn.SetDeadline(time.Now().Add(5 * time.Second))
	conn.Write([]byte{5, 1, 0, 5, 1, 0, 1, 127, 0, 0, 1, 0, 1})

	refused := make([]byte, 12)
	if _, err := io.ReadFull(conn, refused); err != nil || refused[3] == 0 {
		t.Errorf("connect to a closed port: %v, %v", refused, err)
	}

	conn.Close()

	held, err := net.Dial("tcp", local.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	roundTrip(t, held, "held")

	for _, f := range []*Forwarding{local, remote, dynamic} {
		address := f.Addr().String()

		if err := f.Close(); err != nil {
			t.Errorf("closing %s: %v", address, err)
		}

		if conn, err := net.DialTimeout("tcp", address, time.Second); err == nil {
			conn.Close()
			t.Errorf("%s still accepts connections", address)
		}
	}

	held.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := held.Read(make([]byte, 1)); err == nil {
		t.Error("a forwarded connection survived the close")
	}

	if _, err := c.Local(ctx, local.Addr().String(), target); err != nil {
		t.Errorf("the port is not free again: %v", err)
	}
}

func TestAgentForwarding(t *testing.T) {
	dir, err := os.MkdirTemp("", "agent")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { os.RemoveAll(dir) })

	sock := filepath.Join(dir, "s")

	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip(err)
	}

	t.Cleanup(func() { l.Close() })

	keyring := agent.NewKeyring()
	_, private := newKey(t)

	if err := keyring.Add(agent.AddedKey{PrivateKey: private}); err != nil {
		t.Fatal(err)
	}

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}

			go agent.ServeAgent(keyring, conn)
		}
	}()

	t.Setenv("SSH_AUTH_SOCK", sock)

	s := startServer(t, nil)
	cfg, _, _ := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }

	seen := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()

		return slices.Contains(s.started, "agent with 1 keys")
	}

	plain := dial(t, cfg)
	if shell, err := plain.Shell("xterm", 80, 24); err != nil {
		t.Fatal(err)
	} else {
		shell.Close()
	}

	time.Sleep(100 * time.Millisecond)

	if seen() {
		t.Fatal("the agent was forwarded without being asked for")
	}

	cfg.ForwardAgent = true

	c := dial(t, cfg)

	shell, err := c.Shell("xterm", 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	defer shell.Close()

	for deadline := time.Now().Add(5 * time.Second); !seen(); {
		if time.Now().After(deadline) {
			t.Fatal("the server did not reach the agent")
		}

		time.Sleep(20 * time.Millisecond)
	}
}

func TestX11Forwarding(t *testing.T) {
	if d, err := parseDisplay("unix:12.3"); err != nil || d.address != "/tmp/.X11-unix/X12" || d.screen != 3 || d.number != "12" {
		t.Errorf("unix display: %+v, %v", d, err)
	}

	if d, err := parseDisplay("/private/tmp/com.apple.launchd.Ab12/org.xquartz:0.1"); err != nil || d.network != "unix" || d.address != "/private/tmp/com.apple.launchd.Ab12/org.xquartz:0" || d.number != "0" || d.screen != 1 {
		t.Errorf("XQuartz display: %+v, %v", d, err)
	}

	if d, err := parseDisplay("far.example:1"); err != nil || d.network != "tcp" || d.address != "far.example:6001" {
		t.Errorf("TCP display: %+v, %v", d, err)
	}

	for _, bad := range []string{"", "host", ":", ":x"} {
		if _, err := parseDisplay(bad); err == nil {
			t.Errorf("display %q accepted", bad)
		}
	}

	real := []byte("0123456789abcdef")
	entry := func(number string, cookie []byte) []byte {
		out := []byte{1, 0, 0, 4, 'h', 'o', 's', 't', 0, byte(len(number))}
		out = append(out, number...)
		out = append(out, 0, byte(len(cookieName)))
		out = append(out, cookieName...)
		out = append(out, 0, byte(len(cookie)))

		return append(out, cookie...)
	}

	file := filepath.Join(t.TempDir(), "Xauthority")
	os.WriteFile(file, append(entry("7", []byte("another display!")), entry("12", real)...), 0o600)

	if got, err := xauthority(file, "12"); err != nil || !bytes.Equal(got, real) {
		t.Fatalf("cookie: %q, %v", got, err)
	}

	if _, err := xauthority(file, "3"); err == nil {
		t.Error("a cookie for a display that is not in the file")
	}

	local, remote := net.Pipe()
	seen := make(chan []byte, 1)

	go func() {
		setup := make([]byte, 12+20+16+4)
		io.ReadFull(remote, setup)
		seen <- setup
		remote.Write([]byte("drawn"))
	}()

	s := startServer(t, nil)
	cfg, _, _ := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }
	cfg.ForwardX11 = true

	c := dial(t, cfg)
	c.x11Setup = func() (*x11, uint32, error) {
		return &x11{fake: []byte("fake cookie 16 b"), real: real, dial: func() (net.Conn, error) { return local, nil }}, 2, nil
	}

	shell, err := c.Shell("xterm", 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	defer shell.Close()

	select {
	case setup := <-seen:
		if setup[0] != 'l' || string(setup[12:12+len(cookieName)]) != cookieName || !bytes.Equal(setup[32:48], real) || string(setup[48:]) != "draw" {
			t.Errorf("the display received %q", setup)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing reached the display")
	}

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		ok := slices.Contains(s.started, "x11 screen 2 said drawn")
		s.mu.Unlock()

		if ok {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("the answer of the display did not reach the server")
		}
	}
}

func remote(local string) string {
	if runtime.GOOS == "windows" {
		return "/" + filepath.ToSlash(local)
	}

	return local
}

func TestFiles(t *testing.T) {
	s := startServer(t, nil)
	cfg, _, _ := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }

	files, err := dial(t, cfg).Files()
	if err != nil {
		t.Fatal(err)
	}

	defer files.Close()

	dir := filepath.Join(t.TempDir(), "sub")

	if err := files.Mkdir(remote(dir)); err != nil {
		t.Fatal(err)
	}

	f, err := files.Create(remote(filepath.Join(dir, "note.txt")))
	if err != nil {
		t.Fatal(err)
	}

	f.Write([]byte("through sftp"))
	f.Close()

	list, err := files.ReadDir(remote(dir))
	if err != nil || len(list) != 1 || list[0].Name() != "note.txt" || list[0].Size() != 12 {
		t.Fatalf("listing: %v, %v", list, err)
	}

	if data, err := os.ReadFile(filepath.Join(dir, "note.txt")); err != nil || string(data) != "through sftp" {
		t.Errorf("on disk: %q, %v", data, err)
	}

	local := filepath.Join(t.TempDir(), "tree")
	big := bytes.Repeat([]byte("0123456789abcdef"), 40<<10)

	os.MkdirAll(filepath.Join(local, "deep", "er"), 0o755)
	os.MkdirAll(filepath.Join(local, "empty"), 0o755)
	os.WriteFile(filepath.Join(local, "top.txt"), []byte("top"), 0o644)
	os.WriteFile(filepath.Join(local, "deep", "run.sh"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(local, "deep", "er", "big.bin"), big, 0o600)

	ctx := context.Background()
	up := filepath.Join(dir, "up")
	seen := map[string]int64{}

	total := int64(len(big)) + 3 + 10

	if n, err := LocalSize(local); err != nil || n != total {
		t.Errorf("local size: %d, %v", n, err)
	}

	var last int64

	if err := Upload(ctx, files, local, remote(up), func(name string, done int64) {
		if done < last {
			t.Errorf("upload progress went back at %s: %d after %d", name, done, last)
		}

		seen[name], last = done, done
	}); err != nil {
		t.Fatal(err)
	}

	if last != total || seen["big.bin"] == 0 || seen["top.txt"] == 0 {
		t.Errorf("upload progress: %d of %d, %v", last, total, seen)
	}

	if n, err := RemoteSize(ctx, files, remote(up)); err != nil || n != total {
		t.Errorf("remote size: %d, %v", n, err)
	}

	if n, err := RemoteSize(ctx, files, remote(filepath.Join(up, "top.txt"))); err != nil || n != 3 {
		t.Errorf("remote size of a file: %d, %v", n, err)
	}

	if info, err := os.Stat(filepath.Join(up, "deep", "run.sh")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Errorf("uploaded mode: %v, %v", info, err)
	}

	back := filepath.Join(t.TempDir(), "back")
	seen = map[string]int64{}

	last = 0

	if err := Download(ctx, files, remote(up), back, func(name string, done int64) {
		if done < last {
			t.Errorf("download progress went back at %s: %d after %d", name, done, last)
		}

		seen[name], last = done, done
	}); err != nil {
		t.Fatal(err)
	}

	if last != total || seen["big.bin"] == 0 {
		t.Errorf("download progress: %d of %d, %v", last, total, seen)
	}

	if data, err := os.ReadFile(filepath.Join(back, "deep", "er", "big.bin")); err != nil || !bytes.Equal(data, big) {
		t.Errorf("round trip of the large file: %d bytes, %v", len(data), err)
	}

	if info, err := os.Stat(filepath.Join(back, "deep", "run.sh")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Errorf("downloaded mode: %v, %v", info, err)
	}

	if info, err := os.Stat(filepath.Join(back, "empty")); err != nil || !info.IsDir() {
		t.Errorf("empty folder: %v", err)
	}

	single := filepath.Join(t.TempDir(), "one.txt")

	if err := Download(ctx, files, remote(filepath.Join(up, "top.txt")), single, nil); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(single); string(data) != "top" {
		t.Errorf("single file: %q", data)
	}

	stopped, cancel := context.WithCancel(ctx)
	cancel()

	if err := Download(stopped, files, remote(up), filepath.Join(t.TempDir(), "never"), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled download: %v", err)
	}

	if err := Upload(stopped, files, local, remote(filepath.Join(dir, "never")), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled upload: %v", err)
	}

	halfway, stop := context.WithCancel(ctx)
	partial := filepath.Join(t.TempDir(), "partial.bin")

	if err := Download(halfway, files, remote(filepath.Join(up, "deep", "er", "big.bin")), partial, func(string, int64) { stop() }); !errors.Is(err, context.Canceled) {
		t.Errorf("download stopped halfway: %v", err)
	}

	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Errorf("a stopped download left its file: %v", err)
	}

	halfway, stop = context.WithCancel(ctx)

	if err := Upload(halfway, files, filepath.Join(local, "deep", "er", "big.bin"), remote(filepath.Join(dir, "partial.bin")), func(string, int64) { stop() }); !errors.Is(err, context.Canceled) {
		t.Errorf("upload stopped halfway: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "partial.bin")); !os.IsNotExist(err) {
		t.Errorf("a stopped upload left its file: %v", err)
	}

	if _, err := RemoteSize(stopped, files, remote(up)); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled size: %v", err)
	}

	if err := Remove(stopped, files, remote(up)); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled removal: %v", err)
	}

	if _, err := LocalSize(filepath.Join(local, "nothing")); err == nil {
		t.Error("size of what is not there")
	}

	if err := Remove(ctx, files, remote(up)); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(up); !os.IsNotExist(err) {
		t.Errorf("after the removal: %v", err)
	}

	if err := Remove(ctx, files, remote(filepath.Join(dir, "note.txt"))); err != nil {
		t.Error(err)
	}

	if err := Remove(ctx, files, remote(filepath.Join(dir, "nothing"))); err == nil {
		t.Error("removed what is not there")
	}

	kept := filepath.Join(t.TempDir(), "kept.bin")
	os.WriteFile(kept, []byte("old"), 0o644)
	os.WriteFile(filepath.Join(dir, "kept.bin"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(dir, "big.bin"), big, 0o644)

	halfway, stop = context.WithCancel(ctx)

	if err := Download(halfway, files, remote(filepath.Join(dir, "big.bin")), kept, func(string, int64) { stop() }); !errors.Is(err, context.Canceled) {
		t.Errorf("download over a file stopped halfway: %v", err)
	}

	halfway, stop = context.WithCancel(ctx)

	if err := Upload(halfway, files, filepath.Join(dir, "big.bin"), remote(filepath.Join(dir, "kept.bin")), func(string, int64) { stop() }); !errors.Is(err, context.Canceled) {
		t.Errorf("upload over a file stopped halfway: %v", err)
	}

	for _, name := range []string{kept, filepath.Join(dir, "kept.bin")} {
		if data, err := os.ReadFile(name); string(data) != "old" {
			t.Errorf("a stopped transfer lost %s: %q, %v", name, data, err)
		}
	}

	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(kept), ".*")); len(left) > 0 {
		t.Errorf("partial download left %v", left)
	}

	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) > 0 {
		t.Errorf("partial upload left %v", left)
	}

	if err := Download(ctx, files, remote(filepath.Join(dir, "big.bin")), kept, nil); err != nil {
		t.Fatal(err)
	}

	if err := Upload(ctx, files, filepath.Join(dir, "big.bin"), remote(filepath.Join(dir, "kept.bin")), nil); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{kept, filepath.Join(dir, "kept.bin")} {
		if data, _ := os.ReadFile(name); !bytes.Equal(data, big) {
			t.Errorf("overwrite of %s: %d bytes", name, len(data))
		}
	}

	looped := filepath.Join(dir, "looped")
	os.MkdirAll(looped, 0o755)
	os.WriteFile(filepath.Join(looped, "real.txt"), []byte("real"), 0o644)
	os.Symlink(".", filepath.Join(looped, "self"))
	os.Symlink("real.txt", filepath.Join(looped, "link.txt"))

	if n, err := RemoteSize(ctx, files, remote(looped)); err != nil || n != 8 {
		t.Errorf("size of a folder with a loop: %d, %v", n, err)
	}

	got := filepath.Join(t.TempDir(), "looped")

	if err := Download(ctx, files, remote(looped), got, nil); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(filepath.Join(got, "link.txt")); string(data) != "real" {
		t.Errorf("linked file: %q", data)
	}

	if _, err := os.Lstat(filepath.Join(got, "self")); !os.IsNotExist(err) {
		t.Errorf("linked folder was followed: %v", err)
	}
}

type listed struct {
	name string
	dir  bool
}

func (l listed) Name() string { return l.name }
func (l listed) Size() int64  { return 4 }
func (l listed) Mode() os.FileMode {
	if l.dir {
		return os.ModeDir | 0o755
	}

	return 0o644
}
func (l listed) ModTime() time.Time { return time.Time{} }
func (l listed) IsDir() bool        { return l.dir }
func (l listed) Sys() any           { return nil }

type listing []os.FileInfo

func (l listing) ListAt(out []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}

	n := copy(out, l[offset:])
	if offset+int64(n) == int64(len(l)) {
		return n, io.EOF
	}

	return n, nil
}

type hostile struct{ name string }

func (h hostile) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if r.Method == "List" {
		return listing{listed{name: h.name}}, nil
	}

	return listing{listed{name: filepath.Base(r.Filepath), dir: r.Filepath == "/dir"}}, nil
}

func (hostile) Fileread(*sftp.Request) (io.ReaderAt, error) {
	return strings.NewReader("evil"), nil
}

func TestUnsafeNames(t *testing.T) {
	for name, want := range map[string]bool{
		"note.txt": true, ".hidden": true, "a\\b": filepath.Separator == '/', "": false, ".": false, "..": false,
		"../x": false, "a/b": false, "/etc": false,
	} {
		if LocalName(name) != want {
			t.Errorf("LocalName(%q) = %v", name, !want)
		}
	}

	for _, name := range []string{"../escape.txt", "sub/../../escape.txt", "/tmp/escape.txt", `..\escape.txt`, `..\..\escape.txt`} {
		client, server := net.Pipe()
		h := hostile{name}
		rs := sftp.NewRequestServer(server, sftp.Handlers{FileGet: h, FileList: h})

		go rs.Serve()

		files, err := sftp.NewClientPipe(client, client)
		if err != nil {
			t.Fatal(err)
		}

		root := t.TempDir()
		into := filepath.Join(root, "a", "b")
		refused := !LocalName(path.Base(name))

		if _, err := RemoteSize(context.Background(), files, "/dir"); (err != nil) != refused {
			t.Errorf("size with %q listed: %v", name, err)
		}

		if err := Download(context.Background(), files, "/dir", into, nil); (err != nil) != refused {
			t.Errorf("download with %q listed: %v", name, err)
		}

		for _, outside := range []string{filepath.Join(root, "escape.txt"), filepath.Join(root, "a", "escape.txt")} {
			if _, err := os.Stat(outside); err == nil {
				t.Errorf("%q escaped to %s", name, outside)
			}
		}

		files.Close()
		rs.Close()
	}
}

func TestProxyHelper(t *testing.T) {
	switch os.Getenv("SSHCONN_PROXY") {
	case "":
		t.Skip("run by TestProxy")
	case "fail":
		fmt.Fprintln(os.Stderr, "no route to the gateway")
		os.Exit(1)
	}

	os.WriteFile(os.Getenv("SSHCONN_PROXY_MARK"), nil, 0o600)

	conn, err := net.Dial("tcp", os.Getenv("SSHCONN_PROXY"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	go func() {
		io.Copy(conn, os.Stdin)
		conn.Close()
	}()

	io.Copy(os.Stdout, conn)
	os.Exit(0)
}

func TestProxy(t *testing.T) {
	s := startServer(t, nil)
	cfg, _, asked := s.config2(t)
	cfg.Password = func() (string, error) { return "secret", nil }
	cfg.Proxy = `"` + os.Args[0] + `" -test.run=^TestProxyHelper$`

	mark := filepath.Join(t.TempDir(), "used")
	t.Setenv("SSHCONN_PROXY", s.listener.Addr().String())
	t.Setenv("SSHCONN_PROXY_MARK", mark)

	c := dial(t, cfg)

	shell, err := c.Shell("vt100", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Close()

	r := bufio.NewReader(shell)
	until(t, r, "ready")
	fmt.Fprint(shell, "proxied\n")
	until(t, r, "echo proxied")

	if _, err := os.Stat(mark); err != nil || *asked != 1 {
		t.Errorf("proxy command used: %v, host key asked %d times", err, *asked)
	}

	t.Setenv("SSHCONN_PROXY", "fail")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err = Dial(ctx, cfg)
	if !Unreachable(err) || !strings.Contains(err.Error(), "no route to the gateway") {
		t.Errorf("failing proxy command: %v", err)
	}
}

func TestSocks(t *testing.T) {
	for _, c := range []struct {
		name   string
		client []byte
		reply  []byte
		target string
	}{
		{"ipv4", []byte{5, 2, 2, 0, 5, 1, 0, 1, 10, 0, 0, 1, 0x1f, 0x90}, []byte{5, 0}, "10.0.0.1:8080"},
		{"ipv6", append(append([]byte{5, 1, 0, 5, 1, 0, 4}, net.ParseIP("fe80::1")...), 0, 22), []byte{5, 0}, "[fe80::1]:22"},
		{"domain", append(append([]byte{5, 1, 0, 5, 1, 0, 3, 11}, "intranet.la"...), 1, 0), []byte{5, 0}, "intranet.la:256"},
		{"auth only", []byte{5, 1, 2}, []byte{5, 0xff}, ""},
		{"bind", []byte{5, 1, 0, 5, 2, 0, 1}, []byte{5, 0, 5, 7, 0, 1, 0, 0, 0, 0, 0, 0}, ""},
		{"version 4 request", []byte{5, 1, 0, 4, 1, 0, 1}, []byte{5, 0, 5, 7, 0, 1, 0, 0, 0, 0, 0, 0}, ""},
		{"address type", []byte{5, 1, 0, 5, 1, 0, 9}, []byte{5, 0, 5, 8, 0, 1, 0, 0, 0, 0, 0, 0}, ""},
		{"socks4", []byte{4, 1, 0, 80, 10, 0, 0, 1, 0}, nil, ""},
		{"short", []byte{5, 1, 0, 5, 1, 0, 1, 10, 0}, []byte{5, 0}, ""},
	} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}

		got := make(chan []byte, 1)

		go func() {
			client, err := net.Dial("tcp", l.Addr().String())
			if err != nil {
				got <- nil

				return
			}

			defer client.Close()

			client.SetDeadline(time.Now().Add(5 * time.Second))
			client.Write(c.client)
			client.(*net.TCPConn).CloseWrite()

			reply, _ := io.ReadAll(client)
			got <- reply
		}()

		server, err := l.Accept()
		l.Close()

		if err != nil {
			t.Fatal(err)
		}

		server.SetDeadline(time.Now().Add(5 * time.Second))

		target, err := socks(server)
		server.Close()

		if target != c.target || (err == nil) != (c.target != "") {
			t.Errorf("%s: %q, %v; want %q", c.name, target, err, c.target)
		}

		if reply := <-got; !bytes.Equal(reply, c.reply) {
			t.Errorf("%s: replied %v, want %v", c.name, reply, c.reply)
		}
	}
}

func TestRemember(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssh", "known_hosts")
	h := &HostKeys{Path: path}

	key := func() ssh.PublicKey {
		public, _, _ := ed25519.GenerateKey(rand.Reader)
		k, _ := ssh.NewPublicKey(public)

		return k
	}

	first, second, third := key(), key(), key()

	if err := h.remember("first.example:22", first); err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(path)
	os.WriteFile(path, bytes.TrimSuffix(data, []byte("\n")), 0o600)

	if err := h.remember("second.example:2222", second); err != nil {
		t.Fatal(err)
	}

	if err := h.remember("[::1]:22", third); err != nil {
		t.Fatal(err)
	}

	data, _ = os.ReadFile(path)
	if lines := strings.Split(string(data), "\n"); len(lines) != 4 || lines[3] != "" || !strings.HasPrefix(lines[1], "[second.example]:2222 ") || !strings.HasPrefix(lines[2], "::1 ") {
		t.Errorf("known_hosts: %q", data)
	}

	check, err := knownhosts.New(path)
	if err != nil {
		t.Fatal(err)
	}

	addr := &net.TCPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 22}

	for host, k := range map[string]ssh.PublicKey{"first.example:22": first, "second.example:2222": second, "[::1]:22": third} {
		if err := check(host, addr, k); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
}
