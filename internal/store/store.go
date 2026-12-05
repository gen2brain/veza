// Package store keeps the tree of groups and connections.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gen2brain/veza/internal/expect"
)

// Kind tells a group from a connection.
type Kind string

const (
	Group      Kind = "group"
	Connection Kind = "connection"
)

// Protocols in the order they are offered.
var Protocols = []string{"ssh", "telnet", "vnc", "rdp", "serial", "shell"}

var ports = map[string]int{"ssh": 22, "telnet": 23, "vnc": 5900, "rdp": 3389}

// DefaultPort returns the usual port of the protocol, or 0.
func DefaultPort(protocol string) int { return ports[protocol] }

var (
	// ErrNotFound is returned when no node has the identifier.
	ErrNotFound = errors.New("store: not found")
	// ErrCycle is returned when a group would be moved into itself.
	ErrCycle = errors.New("store: a group cannot be moved into itself")
	// ErrNotGroup is returned when the target of an insertion is a connection.
	ErrNotGroup = errors.New("store: not a group")
)

// Settings are the values a connection has and a group passes on; an empty value is inherited.
type Settings struct {
	Protocol string `json:"protocol,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	User     string `json:"user,omitempty"`
	// Key is a private key file.
	Key string `json:"key,omitempty"`
	// Agent is "on" or "off".
	Agent string `json:"agent,omitempty"`
	// ForwardX11 is "on" to let programs on the remote host open windows on the local X display, or "off".
	ForwardX11 string `json:"forward_x11,omitempty"`
	// ForwardAgent is "on" to let the remote host use the local SSH agent, or "off".
	ForwardAgent string `json:"forward_agent,omitempty"`
	// Password is "keyring" when the password is kept in the keyring under the identifier of this node, "keepass"
	// when it is read from the entry Entry of the KeePass database, or "ask".
	Password string `json:"password,omitempty"`
	// Entry identifies an entry of the KeePass database.
	Entry string `json:"entry,omitempty"`
	// Jump is the identifier of the connection to go through, or "none".
	Jump string `json:"jump,omitempty"`
	// ProxyCommand is a local command that carries the SSH connection; %h, %p, %r and %n are replaced.
	ProxyCommand string `json:"proxy_command,omitempty"`
	// Legacy is "on" to offer the old algorithms that old devices need, or "off".
	Legacy string `json:"legacy,omitempty"`
	// Reconnect is "on" to connect again by itself when the connection drops, or "off".
	Reconnect string `json:"reconnect,omitempty"`
	// Log is "on" to write the session to a file, or "off".
	Log string `json:"log,omitempty"`
	// Cluster names the set of sessions that receive what is typed into any of them.
	Cluster string `json:"cluster,omitempty"`
	// Domain is the Windows domain of an RDP login.
	Domain string `json:"domain,omitempty"`
	// ViewOnly is "on" to watch a remote desktop without sending keys or the pointer, or "off".
	ViewOnly string `json:"view_only,omitempty"`
	// Device is the serial device, Baud its speed and Framing its character format such as "8N1".
	Device  string `json:"device,omitempty"`
	Baud    int    `json:"baud,omitempty"`
	Framing string `json:"framing,omitempty"`
	// Scheme, Font and Backspace replace the terminal preferences of the same names when set.
	Scheme    string `json:"scheme,omitempty"`
	Font      string `json:"font,omitempty"`
	Backspace string `json:"backspace,omitempty"`
	// TabTitle is the template of the tab title; empty takes the preference.
	TabTitle string `json:"tab_title,omitempty"`
	// Sound is "off" to keep the sound of a remote desktop on the remote side, or "on".
	Sound string `json:"sound,omitempty"`
}

const (
	On      = "on"
	Off     = "off"
	Keyring = "keyring"
	Ask     = "ask"
	KeePass = "keepass"
	None    = "none"
)

// ErrJump is returned when the jump hosts of a connection cannot be followed.
var ErrJump = errors.New("store: bad jump host")

// Node is a group or a connection.
type Node struct {
	ID       string  `json:"id"`
	Kind     Kind    `json:"kind"`
	Name     string  `json:"name"`
	Children []*Node `json:"children,omitempty"`
	// Forwards are the forwarded ports of an SSH connection; they are not inherited.
	Forwards []Forward `json:"forwards,omitempty"`
	// Expect answers prompts of the session, in order.
	Expect []expect.Rule `json:"expect,omitempty"`
	// Favorite puts the connection at the top of the lists of recent connections.
	Favorite bool `json:"favorite,omitempty"`
	// Script names a Lua script of the scripts folder that runs when the session is connected.
	Script string `json:"script,omitempty"`
	// NoExpect stops the Expect rules of the groups and the common ones from applying here.
	NoExpect bool `json:"no_expect,omitempty"`
	// Before is a local command run before connecting, After one run when the session has ended.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// BeforeKeep keeps Before running while the session lasts; BeforeWait is its time limit, or with BeforeKeep the seconds to wait before connecting.
	BeforeKeep bool `json:"before_keep,omitempty"`
	BeforeWait int  `json:"before_wait,omitempty"`
	// Macros are texts typed into the session on request.
	Macros []Macro `json:"macros,omitempty"`

	Settings

	// Volatile nodes are shown but never saved, such as the hosts of ~/.ssh/config.
	Volatile bool `json:"-"`

	parent *Node
}

// Store is the tree with its file.
type Store struct {
	Root *Node

	path string
	ids  map[string]*Node
}

type document struct {
	Version int     `json:"version"`
	Nodes   []*Node `json:"nodes"`
}

const version = 1

// NewID returns a random identifier.
func NewID() string {
	b := make([]byte, 16)
	rand.Read(b)

	return hex.EncodeToString(b)
}

// New returns an empty store that saves to path.
func New(path string) *Store {
	return &Store{Root: &Node{Kind: Group}, path: path, ids: map[string]*Node{}}
}

// Open reads the store from path; a missing file gives an empty store.
func Open(path string) (*Store, error) {
	s := New(path)

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}

	if err != nil {
		return nil, err
	}

	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("store: %s: %w", path, err)
	}

	if doc.Version > version {
		return nil, fmt.Errorf("store: %s was written by a newer version (%d)", path, doc.Version)
	}

	s.Root.Children = doc.Nodes
	if err := s.index(s.Root); err != nil {
		return nil, fmt.Errorf("store: %s: %w", path, err)
	}

	return s, nil
}

func (s *Store) index(n *Node) error {
	for _, c := range n.Children {
		if c == nil || c.ID == "" || (c.Kind != Group && c.Kind != Connection) {
			return errors.New("a node has no identifier or kind")
		}

		if s.ids[c.ID] != nil {
			return fmt.Errorf("identifier %s is used twice", c.ID)
		}

		if c.Kind == Connection && len(c.Children) > 0 {
			return fmt.Errorf("connection %s has children", c.ID)
		}

		c.parent = n
		s.ids[c.ID] = c

		if err := s.index(c); err != nil {
			return err
		}
	}

	return nil
}

// Save writes the store to its file.
func (s *Store) Save() error {
	nodes := lasting(s.Root.Children)

	data, err := json.MarshalIndent(document{Version: version, Nodes: nodes}, "", "\t")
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

	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()

		return err
	}

	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()

		return err
	}

	if err := tmp.Sync(); err != nil {
		tmp.Close()

		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), s.path)
}

// Find returns the node with the identifier, or nil.
func (s *Store) Find(id string) *Node {
	return s.ids[id]
}

// Parent returns the group that holds the node; the root has none.
func (n *Node) Parent() *Node {
	return n.parent
}

// Add puts a new node at the end of a group.
func (s *Store) Add(parent *Node, n *Node) error {
	return s.Insert(parent, len(parent.Children), n)
}

// Insert puts a new node into a group at the position.
func (s *Store) Insert(parent *Node, pos int, n *Node) error {
	if parent.Kind != Group {
		return ErrNotGroup
	}

	if n.ID == "" {
		n.ID = NewID()
	}

	if s.ids[n.ID] != nil {
		return fmt.Errorf("store: identifier %s is used twice", n.ID)
	}

	if n.Kind == Connection && len(n.Children) > 0 {
		return fmt.Errorf("store: connection %s has children", n.ID)
	}

	s.ids[n.ID] = n

	if err := s.index(n); err != nil {
		s.unindex(n)

		return fmt.Errorf("store: %w", err)
	}

	pos = min(max(pos, 0), len(parent.Children))
	parent.Children = append(parent.Children[:pos], append([]*Node{n}, parent.Children[pos:]...)...)
	n.parent = parent

	return nil
}

func (s *Store) unindex(n *Node) {
	if s.ids[n.ID] == n {
		delete(s.ids, n.ID)
	}

	for _, c := range n.Children {
		if c != nil {
			s.unindex(c)
		}
	}
}

// Remove deletes the node and everything in it.
func (s *Store) Remove(n *Node) error {
	if n.parent == nil || s.ids[n.ID] != n {
		return ErrNotFound
	}

	n.parent.detach(n)
	s.forget(n)

	return nil
}

func (n *Node) detach(child *Node) {
	for i, c := range n.Children {
		if c == child {
			n.Children = append(n.Children[:i], n.Children[i+1:]...)

			break
		}
	}

	child.parent = nil
}

func (s *Store) forget(n *Node) {
	delete(s.ids, n.ID)

	for _, c := range n.Children {
		s.forget(c)
	}
}

// Move puts the node into a group at the position.
func (s *Store) Move(n, parent *Node, pos int) error {
	if n.parent == nil || s.ids[n.ID] != n {
		return ErrNotFound
	}

	if parent.Kind != Group {
		return ErrNotGroup
	}

	for p := parent; p != nil; p = p.parent {
		if p == n {
			return ErrCycle
		}
	}

	if n.parent == parent {
		for i, c := range parent.Children {
			if c == n && i < pos {
				pos--
			}
		}
	}

	n.parent.detach(n)

	pos = min(max(pos, 0), len(parent.Children))
	parent.Children = append(parent.Children[:pos], append([]*Node{n}, parent.Children[pos:]...)...)
	n.parent = parent

	return nil
}

func lasting(nodes []*Node) []*Node {
	out := []*Node{}

	for _, n := range nodes {
		if n.Volatile {
			continue
		}

		if len(n.Children) > 0 {
			copied := *n
			copied.Children = lasting(n.Children)
			n = &copied
		}

		out = append(out, n)
	}

	return out
}

// ChildPort returns the port a connection with the protocol gets inside this group when it sets none.
func (n *Node) ChildPort(protocol string) int {
	for p := n; p != nil; p = p.parent {
		if p.Port != 0 && (p.Protocol == "" || p.Protocol == protocol) {
			return p.Port
		}
	}

	return ports[protocol]
}

// Resolve returns the settings of the node with the inherited values and the defaults filled in.
func (n *Node) Resolve() Settings {
	return n.Inherit().Defaults()
}

// Inherit returns the settings of the node with the inherited values filled in and unset values left empty.
func (n *Node) Inherit() Settings {
	out := n.Settings

	for p := n.parent; p != nil; p = p.parent {
		if out.Protocol == "" {
			out.Protocol = p.Protocol
		}

		if out.Port == 0 && (p.Protocol == "" || p.Protocol == out.Protocol || out.Protocol == "") {
			out.Port = p.Port
		}

		if out.User == "" {
			out.User = p.User
		}

		if out.Key == "" {
			out.Key = p.Key
		}

		if out.Agent == "" {
			out.Agent = p.Agent
		}

		if out.ForwardAgent == "" {
			out.ForwardAgent = p.ForwardAgent
		}

		if out.ForwardX11 == "" {
			out.ForwardX11 = p.ForwardX11
		}

		if out.Password == "" {
			out.Password = p.Password
			out.Entry = p.Entry
		}

		if out.Jump == "" {
			out.Jump = p.Jump
		}

		if out.ProxyCommand == "" {
			out.ProxyCommand = p.ProxyCommand
		}

		if out.Legacy == "" {
			out.Legacy = p.Legacy
		}

		if out.Reconnect == "" {
			out.Reconnect = p.Reconnect
		}

		if out.Log == "" {
			out.Log = p.Log
		}

		if out.Cluster == "" {
			out.Cluster = p.Cluster
		}

		if out.Baud == 0 {
			out.Baud = p.Baud
		}

		if out.Domain == "" {
			out.Domain = p.Domain
		}

		if out.ViewOnly == "" {
			out.ViewOnly = p.ViewOnly
		}

		if out.Framing == "" {
			out.Framing = p.Framing
		}

		if out.Scheme == "" {
			out.Scheme = p.Scheme
		}

		if out.Font == "" {
			out.Font = p.Font
		}

		if out.Backspace == "" {
			out.Backspace = p.Backspace
		}

		if out.TabTitle == "" {
			out.TabTitle = p.TabTitle
		}

		if out.Sound == "" {
			out.Sound = p.Sound
		}
	}

	if out.Legacy == "" {
		out.Legacy = Off
	}

	if out.Reconnect == "" {
		out.Reconnect = Off
	}

	if out.Log == "" {
		out.Log = Off
	}

	if out.ViewOnly == "" {
		out.ViewOnly = Off
	}

	if out.Sound == "" {
		out.Sound = On
	}

	if out.ForwardAgent == "" {
		out.ForwardAgent = Off
	}

	if out.ForwardX11 == "" {
		out.ForwardX11 = Off
	}

	return out
}

// Defaults fills the values nothing has set.
func (out Settings) Defaults() Settings {
	if out.Protocol == "" {
		out.Protocol = Protocols[0]
	}

	if out.Port == 0 {
		out.Port = ports[out.Protocol]
	}

	if out.Agent == "" {
		out.Agent = On
	}

	if out.Password == "" {
		out.Password = Ask
	}

	if out.Jump == None {
		out.Jump = ""
	}

	if strings.EqualFold(out.ProxyCommand, None) {
		out.ProxyCommand = ""
	}

	return out
}

// Path returns the names from the top group down to the node.
func (n *Node) Path() []string {
	var out []string

	for p := n; p != nil && p.parent != nil; p = p.parent {
		out = append([]string{p.Name}, out...)
	}

	return out
}

// Automation returns the Expect rules and local commands of n, each from the nearest node that sets it; the rules are nil when nothing decides them.
func (n *Node) Automation() (rules []expect.Rule, before, after string) {
	for p := n; p != nil; p = p.parent {
		if rules == nil && len(p.Expect) > 0 {
			rules = p.Expect
		}

		if rules == nil && p.NoExpect {
			rules = []expect.Rule{}
		}

		if before == "" {
			before = p.Before
		}

		if after == "" {
			after = p.After
		}
	}

	return rules, before, after
}

// BeforeOptions returns BeforeKeep and BeforeWait of the node whose Before applies to n.
func (n *Node) BeforeOptions() (keep bool, wait int) {
	for p := n; p != nil; p = p.parent {
		if p.Before != "" {
			return p.BeforeKeep, p.BeforeWait
		}
	}

	return false, 0
}

// PasswordOwner returns the node under whose identifier the password of n is kept in the keyring, or nil.
func (n *Node) PasswordOwner() *Node {
	for p := n; p != nil; p = p.parent {
		switch p.Password {
		case Keyring:
			return p
		case Ask, KeePass:
			return nil
		}
	}

	return nil
}

// Jumps returns the connections to go through to reach n, the first one to dial first.
func (s *Store) Jumps(n *Node) ([]*Node, error) {
	var out []*Node

	seen := map[*Node]bool{n: true}

	for at := n; ; {
		id := at.Resolve().Jump
		if id == "" {
			return out, nil
		}

		next := s.ids[id]
		if next == nil || next.Kind != Connection {
			return nil, fmt.Errorf("%w: the jump host of %q does not exist", ErrJump, at.Name)
		}

		if seen[next] {
			return nil, fmt.Errorf("%w: %q is its own jump host", ErrJump, next.Name)
		}

		if next.Resolve().Protocol != "ssh" {
			return nil, fmt.Errorf("%w: %q is not an SSH connection", ErrJump, next.Name)
		}

		seen[next] = true
		out = append([]*Node{next}, out...)
		at = next
	}
}

// Walk calls f for every node below n, parents first.
func (n *Node) Walk(f func(*Node)) {
	for _, c := range n.Children {
		f(c)
		c.Walk(f)
	}
}
