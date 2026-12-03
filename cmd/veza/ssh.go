package main

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"golang.org/x/crypto/ssh"

	"github.com/gen2brain/veza/internal/sshconn"
	"github.com/gen2brain/veza/internal/store"
)

const (
	termName  = "xterm-256color"
	keepalive = 30 * time.Second
)

var defaultKeys = []string{"id_ed25519", "id_ecdsa", "id_rsa"}

type sshStream struct {
	*sshconn.Shell

	client *sshconn.Client
	stop   context.CancelFunc
}

func (s *sshStream) Close() error {
	s.stop()
	s.Shell.Close()

	return s.client.Close()
}

func openSSH(n *store.Node) {
	settings := n.Resolve()

	if settings.Host == "" {
		iup.MessageError(iup.GetHandle("dlg"), "The connection has no host.")

		return
	}

	name := settings.User
	if name == "" {
		if u, err := user.Current(); err == nil {
			name = u.Username
		}
	}

	target := fmt.Sprintf("%s@%s", name, settings.Host)
	home, _ := os.UserHomeDir()

	cfg := &sshconn.Config{
		Host:  settings.Host,
		Port:  settings.Port,
		User:  name,
		Agent: true,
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
		Passphrase: func(file string) ([]byte, error) {
			return secret("Passphrase", "Passphrase for "+file)
		},
		Password: func() (string, error) {
			b, err := secret("Password", "Password for "+target)

			return string(b), err
		},
		Challenge: func(_, instruction string, questions []string, echos []bool) ([]string, error) {
			answers := make([]string, len(questions))

			for i, q := range questions {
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

	for _, k := range defaultKeys {
		if file := filepath.Join(home, ".ssh", k); exists(file) {
			cfg.Keys = append(cfg.Keys, file)
		}
	}

	openStream(n.Name, func(ctx context.Context, t *streamTab) (stream, error) {
		t.print(fmt.Sprintf("Connecting to %s, port %d...\r\n", target, settings.Port))

		cfg.Banner = func(text string) { t.print(crlf(text)) }

		client, err := sshconn.Dial(ctx, cfg)
		if err != nil {
			return nil, err
		}

		size := askMain(func() [2]int {
			cols, rows := t.size()

			return [2]int{cols, rows}
		})

		shell, err := client.Shell(termName, size[0], size[1])
		if err != nil {
			client.Close()

			return nil, err
		}

		alive, stop := context.WithCancel(ctx)

		go client.Keepalive(alive, keepalive)

		return &sshStream{Shell: shell, client: client, stop: stop}, nil
	})
}

type answer struct {
	value string
	ok    bool
}

func (a answer) unpack() (string, bool) { return a.value, a.ok }

func secret(title, label string) ([]byte, error) {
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
