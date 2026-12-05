package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"golang.org/x/crypto/ssh"

	"github.com/gen2brain/veza/internal/sshconn"
	"github.com/gen2brain/veza/internal/store"
	"github.com/gen2brain/veza/internal/termlog"
)

const termName = "xterm-256color"

var defaultKeys = []string{"id_ed25519", "id_ecdsa", "id_rsa"}

type sshStream struct {
	*sshconn.Shell

	clients  []*sshconn.Client
	forwards []*sshconn.Forwarding
	stop     context.CancelFunc
}

func (s *sshStream) Close() error {
	s.stop()

	for _, f := range s.forwards {
		f.Close()
	}

	s.Shell.Close()

	return closeClients(s.clients)
}

func closeClients(clients []*sshconn.Client) error {
	var err error

	for _, client := range slices.Backward(clients) {
		if e := client.Close(); e != nil && err == nil {
			err = e
		}
	}

	return err
}

func sshTarget(n *store.Node) (endpoint, string) {
	e := resolveSSH(n)

	return e, fmt.Sprintf("%s@%s", e.User, e.Host)
}

func proxyCommand(command string, via *sshconn.Client, host string, port int, user, name string) string {
	if command == "" || via != nil {
		return ""
	}

	tokens := map[byte]string{'h': host, 'p': strconv.Itoa(port), 'r': user, 'n': name, '%': "%"}

	var b strings.Builder

	for i := 0; i < len(command); i++ {
		if command[i] == '%' && i+1 < len(command) {
			if value, ok := tokens[command[i+1]]; ok {
				b.WriteString(value)
				i++

				continue
			}
		}

		b.WriteByte(command[i])
	}

	return b.String()
}

func sshConfig(n *store.Node, via *sshconn.Client, k *keeper) *sshconn.Config {
	settings, target := sshTarget(n)
	home, _ := os.UserHomeDir()

	saved, haveSaved := "", false

	if owner := n.PasswordOwner(); owner != nil {
		if value, err := savedPassword(owner.ID); err == nil {
			saved, haveSaved = value, true
		}
	}

	var failed error

	if settings.Password == store.KeePass {
		if saved, failed = keepassPassword(n, askFromSession); failed == nil {
			haveSaved = true
		}
	}

	cfg := &sshconn.Config{
		Host:         settings.Host,
		Port:         settings.Port,
		User:         settings.User,
		Agent:        settings.Agent == store.On,
		ForwardAgent: settings.ForwardAgent == store.On,
		ForwardX11:   settings.ForwardX11 == store.On,
		Via:          via,
		Legacy:       settings.Legacy == store.On,
		Proxy:        proxyCommand(settings.ProxyCommand, via, settings.Host, settings.Port, settings.User, n.Inherit().Host),
		HostKeys: &sshconn.HostKeys{
			Path:     filepath.Join(home, ".ssh", "known_hosts"),
			ReadOnly: []string{"/etc/ssh/ssh_known_hosts"},
			Unknown: func(host string, key ssh.PublicKey) bool {
				return askMain(func() bool {
					text := fmt.Sprintf("The host %s is not known.\n\n%s key fingerprint:\n%s\n\nAccept the key and remember it?",
						host, key.Type(), ssh.FingerprintSHA256(key))

					return iup.Alarm("Unknown host", text, "Accept", "Cancel", "") == 1
				})
			},
		},
		Passphrase: keyPassphrase(),
		Password: func() (string, error) {
			if failed != nil {
				return "", failed
			}

			if haveSaved {
				haveSaved = false

				return saved, nil
			}

			if k != nil {
				return k.ask(n, target)
			}

			b, err := askSecret("Password", "Password for "+target)

			return string(b), err
		},
		Challenge: func(_, instruction string, questions []string, echos []bool) ([]string, error) {
			answers := make([]string, len(questions))

			for i, q := range questions {
				if haveSaved && len(questions) == 1 && !echos[i] {
					haveSaved = false
					answers[i] = saved

					continue
				}

				label := q
				if instruction != "" {
					label = instruction + "\n" + q
				}

				value, ok := askMain(func() answer {
					v, ok := askText(target, label, !echos[i])

					return answer{v, ok}
				}).unpack()
				if !ok {
					return nil, context.Canceled
				}

				answers[i] = value
			}

			return answers, nil
		},
	}

	cfg.Keys = settings.keys

	return cfg
}

func openSSH(n *store.Node, with launch) *streamTab {
	if n.Resolve().Host == "" {
		iup.MessageError(iup.GetHandle("dlg"), "The connection has no host.")

		return nil
	}

	hops, err := sshHops(n)
	if err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return nil
	}

	if !keepassReady(hops...) {
		return nil
	}

	target := resolveSSH(n)

	options, err := sessionOptions(n, target.Host, target.Port, target.User)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			iup.MessageError(iup.GetHandle("dlg"), err.Error())
		}

		return nil
	}

	options.launch = with

	var current atomic.Pointer[sshconn.Client]

	options.remote = current.Load
	options.facts = func() [][2]string {
		var rows [][2]string

		if len(hops) > 1 {
			names := make([]string, 0, len(hops)-1)
			for _, hop := range hops[:len(hops)-1] {
				names = append(names, hop.Name)
			}

			rows = append(rows, [2]string{"Through", strings.Join(names, ", then ")})
		}

		for _, f := range append(append([]store.Forward{}, n.Forwards...), target.forwards...) {
			rows = append(rows, [2]string{"Forward", f.String()})
		}

		return rows
	}

	return openStream(n.Name, options, func(ctx context.Context, t *streamTab) (stream, error) {
		clients, err := dialHops(ctx, hops, t.print, &t.keep)
		if err != nil {
			return nil, err
		}

		size := askMain(func() [2]int {
			cols, rows := t.size()

			return [2]int{cols, rows}
		})

		last := clients[len(clients)-1]
		current.Store(last)

		shell, err := last.Shell(termName, size[0], size[1])
		if err != nil {
			closeClients(clients)

			return nil, err
		}

		alive, stop := context.WithCancel(ctx)

		if settings.Keepalive > 0 {
			for _, c := range clients {
				go c.Keepalive(alive, time.Duration(settings.Keepalive)*time.Second)
			}
		}

		return &sshStream{Shell: shell, clients: clients, forwards: startForwards(ctx, t, last, append(append([]store.Forward{}, n.Forwards...), resolveSSH(n).forwards...)), stop: stop}, nil
	})
}

func dialHops(ctx context.Context, hops []*store.Node, say func(string), k *keeper) ([]*sshconn.Client, error) {
	var clients []*sshconn.Client

	for i, hop := range hops {
		settings, target := sshTarget(hop)

		if len(clients) == 0 && settings.ProxyCommand != "" {
			say(fmt.Sprintf("Connecting to %s, port %d, through the proxy command...\r\n", target, settings.Port))
		} else {
			say(fmt.Sprintf("Connecting to %s, port %d...\r\n", target, settings.Port))
		}

		var via *sshconn.Client
		if len(clients) > 0 {
			via = clients[len(clients)-1]
		}

		var last *keeper
		if i == len(hops)-1 {
			last = k
		}

		cfg := sshConfig(hop, via, last)
		cfg.Banner = func(text string) { say(crlf(text)) }

		client, err := sshconn.Dial(ctx, cfg)
		if err != nil {
			closeClients(clients)

			return nil, err
		}

		client.X11Error = func(err error) {
			say("\033[33mX11 forwarding is off: " + err.Error() + "\033[0m\r\n")
		}

		clients = append(clients, client)
	}

	return clients, nil
}

func keyPassphrase() func(file string) ([]byte, error) {
	asked := map[string]int{}

	return func(file string) ([]byte, error) {
		account := "key:" + file
		asked[file]++

		if asked[file] == 1 {
			if value, err := savedPassword(account); err == nil && value != "" {
				return []byte(value), nil
			}
		} else {
			forgetPassword(account)
		}

		label := "Passphrase for " + file
		if asked[file] > 1 {
			label = "That was not it. Passphrase for " + file
		}

		missing := keyringMissing()

		reply := askMain(func() kept { return askKeep("Passphrase", label, "Keep it in the keyring", missing) })
		if !reply.ok {
			return nil, context.Canceled
		}

		if reply.keep && opens(file, reply.value) {
			if err := savePassword(account, reply.value); err != nil {
				onMain(func() { iup.MessageError(iup.GetHandle("dlg"), keyringError(err)) })
			}
		}

		return []byte(reply.value), nil
	}
}

func opens(file, passphrase string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}

	_, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))

	return err == nil
}

type answer struct {
	value string
	ok    bool
}

func (a answer) unpack() (string, bool) { return a.value, a.ok }

func askSecret(title, label string) ([]byte, error) {
	value, ok := askMain(func() answer {
		v, ok := askText(title, label, true)

		return answer{v, ok}
	}).unpack()
	if !ok {
		return nil, context.Canceled
	}

	return []byte(value), nil
}

func exists(file string) bool {
	_, err := os.Stat(file)

	return err == nil
}

func crlf(text string) string {
	out := make([]byte, 0, len(text)+8)

	for i := 0; i < len(text); i++ {
		if text[i] == '\n' && (i == 0 || text[i-1] != '\r') {
			out = append(out, '\r')
		}

		out = append(out, text[i])
	}

	return string(out)
}

func startForwards(ctx context.Context, t *streamTab, c *sshconn.Client, list []store.Forward) []*sshconn.Forwarding {
	var out []*sshconn.Forwarding

	for _, f := range list {
		var (
			running *sshconn.Forwarding
			err     error
		)

		switch f.Kind {
		case store.Local:
			running, err = c.Local(ctx, f.Listen, f.Target)
		case store.Remote:
			running, err = c.Remote(f.Listen, f.Target)
		case store.Dynamic:
			running, err = c.Dynamic(ctx, f.Listen)
		}

		if err != nil {
			t.print(fmt.Sprintf("\033[31mForward %s failed: %v\033[0m\r\n", f, err))

			continue
		}

		t.print(fmt.Sprintf("\033[2mForward %s is listening on %s\033[0m\r\n", f, running.Addr()))
		out = append(out, running)
	}

	return out
}

func sessionOptions(n *store.Node, host string, port int, userName string) (streamOptions, error) {
	resolved := n.Resolve()
	options := streamOptions{reconnect: resolved.Reconnect == store.On, cluster: resolved.Cluster, macros: allMacros(n), node: n,
		lookup: variables(n, host, port, userName, false)}

	var err error
	if options.automation, err = automate(n, host, port, userName); err != nil {
		return options, err
	}

	if resolved.Log == store.On {
		options.logFile = filepath.Join(logDir(), termlog.Name(n.Name, time.Now().Format("20060102-150405")))
	}

	return options, nil
}
