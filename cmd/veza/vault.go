package main

import (
	"context"
	"sync"
	"time"

	"github.com/gen2brain/secret"
)

const (
	vaultService = "veza"
	vaultTimeout = time.Minute
)

var vault struct {
	once  sync.Once
	store *secret.Store
	err   error
}

func keyring() (*secret.Store, error) {
	vault.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), vaultTimeout)
		defer cancel()

		vault.store, vault.err = secret.Open(ctx)
	})

	return vault.store, vault.err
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
