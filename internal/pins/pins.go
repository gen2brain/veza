// Package pins remembers the certificate fingerprints of hosts.
package pins

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Store is a file of host names and their fingerprints.
type Store struct {
	path string

	mu    sync.Mutex
	hosts map[string]string
}

// Open reads the file at path; a missing file gives an empty store.
func Open(path string) (*Store, error) {
	s := &Store{path: path, hosts: map[string]string{}}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}

	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(data, &s.hosts); err != nil {
		return nil, err
	}

	if s.hosts == nil {
		s.hosts = map[string]string{}
	}

	return s, nil
}

// Get returns the fingerprint remembered for host.
func (s *Store) Get(host string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	fingerprint, ok := s.hosts[host]

	return fingerprint, ok
}

// Set remembers the fingerprint of host and writes the file.
func (s *Store) Set(host, fingerprint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.hosts[host] = fingerprint

	data, err := json.MarshalIndent(s.hosts, "", "\t")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".*")
	if err != nil {
		return err
	}

	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()

		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), s.path)
}
