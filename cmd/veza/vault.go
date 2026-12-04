package main

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/secret"

	"github.com/gen2brain/veza/internal/store"
)

const (
	vaultService = "veza"
	vaultTimeout = time.Minute
)

var vault struct {
	mu    sync.Mutex
	store *secret.Store
}

func keyring() (*secret.Store, error) {
	vault.mu.Lock()
	defer vault.mu.Unlock()

	if vault.store != nil {
		return vault.store, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), vaultTimeout)
	defer cancel()

	s, err := secret.Open(ctx)
	if err != nil {
		return nil, err
	}

	vault.store = s

	return s, nil
}

func keyringMissing() string {
	_, err := keyring()

	switch {
	case err == nil:
		return ""
	case errors.Is(err, secret.ErrUnsupported) && runtime.GOOS != "windows" && runtime.GOOS != "darwin":
		return "No keyring service is running, so the password cannot be kept. A Secret Service on D-Bus keeps passwords: GNOME Keyring, KWallet, or KeePassXC with its Secret Service integration enabled."
	case errors.Is(err, secret.ErrUnsupported):
		return "This system has no keyring, so the password cannot be kept."
	}

	return "The keyring cannot be used: " + err.Error()
}

type keeper struct {
	mu    sync.Mutex
	node  *store.Node
	owner string
	value string
	want  bool
	asked bool
}

func (k *keeper) ask(n *store.Node, target string) (string, error) {
	missing := keyringMissing()

	label := "Password for " + target

	k.mu.Lock()
	if k.asked {
		label = "That was not it. " + label
	}
	k.mu.Unlock()

	reply := askMain(func() kept { return askKeep("Password", label, "Keep it in the keyring", missing) })
	if !reply.ok {
		return "", context.Canceled
	}

	k.mu.Lock()
	k.node, k.value, k.want, k.owner, k.asked = n, reply.value, reply.keep && missing == "", "", true

	if owner := n.PasswordOwner(); owner != nil {
		k.owner = owner.ID
	}
	k.mu.Unlock()

	return reply.value, nil
}

func (k *keeper) unconfirmed() bool {
	k.mu.Lock()
	defer k.mu.Unlock()

	want := k.want
	k.want, k.value, k.asked = false, "", false

	return want
}

func (k *keeper) proven() {
	k.mu.Lock()
	n, owner, value, want := k.node, k.owner, k.value, k.want
	k.want, k.value, k.asked = false, "", false
	k.mu.Unlock()

	if !want || n == nil {
		return
	}

	id := owner
	if id == "" {
		id = n.ID
	}

	if err := savePassword(id, value); err != nil {
		onMain(func() { iup.MessageError(iup.GetHandle("dlg"), keyringError(err)) })

		return
	}

	if owner == "" && n.Password != store.Keyring {
		onMain(func() {
			n.Password = store.Keyring
			save()
		})
	}
}

func savedPassword(id string) (string, error) {
	s, err := keyring()
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), vaultTimeout)
	defer cancel()

	value, err := s.Get(ctx, vaultService, id)

	return string(value), err
}

func savePassword(id, password string) error {
	s, err := keyring()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), vaultTimeout)
	defer cancel()

	return s.Set(ctx, vaultService, id, []byte(password))
}

func forgetPassword(id string) {
	s, err := keyring()
	if err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), vaultTimeout)
	defer cancel()

	s.Delete(ctx, vaultService, id)
}
