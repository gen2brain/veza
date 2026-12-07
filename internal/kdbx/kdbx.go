// Package kdbx reads the entries of a KeePass database file.
package kdbx

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/tobischo/gokeepasslib/v3"
)

var (
	// ErrCredentials is returned when the password or the key file does not open the database.
	ErrCredentials = errors.New("kdbx: wrong password or key file")
	// ErrNotFound is returned when the database has no such entry.
	ErrNotFound = errors.New("kdbx: no such entry")
)

// Entry is one entry of a database.
type Entry struct {
	// ID identifies the entry and stays the same when it is renamed or moved.
	ID string
	// Path is the names of the groups down to the entry and its title.
	Path     []string
	Title    string
	User     string
	URL      string
	Password string
}

// DB is an opened database.
type DB struct {
	entries []Entry
	byID    map[string]int
}

// Open reads the database at path with the password, the key file, or both; an empty value is not used.
func Open(path, password, keyFile string) (*DB, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var (
		credentials *gokeepasslib.DBCredentials
		key         []byte
	)

	if keyFile != "" {
		if key, err = os.ReadFile(keyFile); err != nil {
			return nil, fmt.Errorf("kdbx: key file: %w", err)
		}
	}

	switch {
	case keyFile != "" && password != "":
		credentials, err = gokeepasslib.NewPasswordAndKeyDataCredentials(password, key)
	case keyFile != "":
		credentials, err = gokeepasslib.NewKeyDataCredentials(key)
	default:
		credentials = gokeepasslib.NewPasswordCredentials(password)
	}

	if err != nil {
		return nil, fmt.Errorf("kdbx: key file: %w", err)
	}

	file := gokeepasslib.NewDatabase()
	file.Credentials = credentials

	if err := gokeepasslib.NewDecoder(bytes.NewReader(data)).Decode(file); err != nil {
		if wrongKey(err) {
			return nil, ErrCredentials
		}

		return nil, fmt.Errorf("kdbx: %s: %w", path, err)
	}

	return load(path, file)
}

func load(path string, file *gokeepasslib.Database) (*DB, error) {
	if file.Content == nil || file.Content.Root == nil {
		return nil, fmt.Errorf("kdbx: %s has no entries tree", path)
	}

	if err := file.UnlockProtectedEntries(); err != nil {
		return nil, fmt.Errorf("kdbx: %s: %w", path, err)
	}

	db := &DB{byID: map[string]int{}}

	var bin string
	if file.Content.Meta != nil && file.Content.Meta.RecycleBinEnabled.Bool {
		bin = hex.EncodeToString(file.Content.Meta.RecycleBinUUID[:])
	}

	for i := range file.Content.Root.Groups {
		g := &file.Content.Root.Groups[i]

		var path []string
		if len(file.Content.Root.Groups) > 1 {
			path = []string{g.Name}
		}

		db.walk(g, path, bin)
	}

	return db, nil
}

func wrongKey(err error) bool {
	return errors.Is(err, gokeepasslib.ErrInvalidDatabaseOrCredentials) || strings.Contains(err.Error(), "Wrong password")
}

func (db *DB) walk(g *gokeepasslib.Group, path []string, bin string) {
	if bin != "" && hex.EncodeToString(g.UUID[:]) == bin {
		return
	}

	for i := range g.Entries {
		e := &g.Entries[i]
		entry := Entry{
			ID:       hex.EncodeToString(e.UUID[:]),
			Title:    e.GetTitle(),
			User:     e.GetContent("UserName"),
			URL:      e.GetContent("URL"),
			Password: e.GetPassword(),
		}
		entry.Path = append(append([]string{}, path...), entry.Title)

		db.byID[entry.ID] = len(db.entries)
		db.entries = append(db.entries, entry)
	}

	for i := range g.Groups {
		db.walk(&g.Groups[i], append(append([]string{}, path...), g.Groups[i].Name), bin)
	}
}

// Entry returns the entry with the identifier.
func (db *DB) Entry(id string) (Entry, error) {
	if i, ok := db.byID[id]; ok {
		return db.entries[i], nil
	}

	return Entry{}, ErrNotFound
}

// Find returns the entries whose path, user name or URL contains every word of the query, ignoring case.
func (db *DB) Find(query string) []Entry {
	words := strings.Fields(strings.ToLower(query))

	var out []Entry

next:
	for _, e := range db.entries {
		text := strings.ToLower(strings.Join(e.Path, "/") + "\n" + e.User + "\n" + e.URL)

		for _, w := range words {
			if !strings.Contains(text, w) {
				continue next
			}
		}

		out = append(out, e)
	}

	return out
}
