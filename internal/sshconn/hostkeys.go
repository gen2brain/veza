package sshconn

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// ErrHostKeyRejected is returned when the user does not accept the key of an unknown host.
var ErrHostKeyRejected = errors.New("sshconn: the host key was not accepted")

// ChangedError is returned when a host presents a key that differs from the one on record.
type ChangedError struct {
	Host string
	Key  ssh.PublicKey
	Want []knownhosts.KnownKey
}

func (e *ChangedError) Error() string {
	return fmt.Sprintf("sshconn: the host key of %s has changed (%s %s), the known key is at %s:%d",
		e.Host, e.Key.Type(), ssh.FingerprintSHA256(e.Key), e.Want[0].Filename, e.Want[0].Line)
}

// HostKeys checks host keys against known_hosts files.
type HostKeys struct {
	// Path is the file new keys are added to.
	Path string
	// ReadOnly are more files to check.
	ReadOnly []string
	// Unknown decides if the key of a host that is not on record is accepted and remembered.
	Unknown func(host string, key ssh.PublicKey) bool

	mu sync.Mutex
}

func (h *HostKeys) checker() (ssh.HostKeyCallback, error) {
	var files []string

	for _, f := range append([]string{h.Path}, h.ReadOnly...) {
		if _, err := os.Stat(f); err == nil {
			files = append(files, f)
		}
	}

	return knownhosts.New(files...)
}

func (h *HostKeys) algorithms(address string, remote net.Addr) []string {
	check, err := h.checker()
	if err != nil {
		return nil
	}

	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil
	}

	probe, err := ssh.NewPublicKey(public)
	if err != nil {
		return nil
	}

	var known *knownhosts.KeyError
	if !errors.As(check(address, remote, probe), &known) {
		return nil
	}

	var out []string

	seen := map[string]bool{}

	for _, k := range known.Want {
		names := []string{k.Key.Type()}
		if k.Key.Type() == ssh.KeyAlgoRSA {
			names = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
		}

		for _, n := range names {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}

	return out
}

func (h *HostKeys) check(address string, remote net.Addr, key ssh.PublicKey) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	check, err := h.checker()
	if err != nil {
		return err
	}

	err = check(address, remote, key)

	var known *knownhosts.KeyError
	if !errors.As(err, &known) {
		return err
	}

	if len(known.Want) > 0 {
		return &ChangedError{Host: address, Key: key, Want: known.Want}
	}

	if h.Unknown == nil || !h.Unknown(address, key) {
		return ErrHostKeyRejected
	}

	return h.remember(address, key)
}

func (h *HostKeys) remember(address string, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(h.Path), 0o700); err != nil {
		return err
	}

	f, err := os.OpenFile(h.Path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}

	line := knownhosts.Line([]string{knownhosts.Normalize(address)}, key) + "\n"

	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			line = "\n" + line
		}
	}

	if _, err := f.WriteString(line); err != nil {
		f.Close()

		return err
	}

	return f.Close()
}
