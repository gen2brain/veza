package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func sample(t *testing.T) (*Store, map[string]*Node) {
	t.Helper()

	s := New(filepath.Join(t.TempDir(), "sub", "connections.json"))
	n := map[string]*Node{
		"lab":    {Kind: Group, Name: "lab", Settings: Settings{User: "admin"}},
		"old":    {Kind: Group, Name: "old", Settings: Settings{Protocol: "telnet", Port: 2323}},
		"web":    {Kind: Connection, Name: "web", Settings: Settings{Host: "web.example"}},
		"switch": {Kind: Connection, Name: "switch", Settings: Settings{Host: "10.0.0.2"}},
		"win":    {Kind: Connection, Name: "win", Settings: Settings{Host: "win.example", Protocol: "rdp", User: "milan"}},
	}

	for _, step := range [][2]string{{"", "lab"}, {"lab", "old"}, {"lab", "web"}, {"old", "switch"}, {"old", "win"}} {
		parent := s.Root
		if step[0] != "" {
			parent = n[step[0]]
		}

		if err := s.Add(parent, n[step[1]]); err != nil {
			t.Fatal(err)
		}
	}

	return s, n
}

func TestResolve(t *testing.T) {
	_, n := sample(t)

	for name, want := range map[string]Settings{
		"web":    {Protocol: "ssh", Host: "web.example", Port: 22, User: "admin", Agent: On, Password: Ask, Legacy: Off},
		"switch": {Protocol: "telnet", Host: "10.0.0.2", Port: 2323, User: "admin", Agent: On, Password: Ask, Legacy: Off},
		"win":    {Protocol: "rdp", Host: "win.example", Port: 3389, User: "milan", Agent: On, Password: Ask, Legacy: Off},
		"old":    {Protocol: "telnet", Port: 2323, User: "admin", Agent: On, Password: Ask, Legacy: Off},
	} {
		if got := n[name].Resolve(); got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}

	if got := n["switch"].Path(); !reflect.DeepEqual(got, []string{"lab", "old", "switch"}) {
		t.Errorf("path: %v", got)
	}
}

func TestSaveOpen(t *testing.T) {
	s, n := sample(t)

	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Stat(s.path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("file mode: %v, %v", info.Mode(), err)
	}

	again, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}

	for name, node := range n {
		got := again.Find(node.ID)
		if got == nil || got.Name != name || got.Resolve() != node.Resolve() || !reflect.DeepEqual(got.Path(), node.Path()) {
			t.Errorf("%s after reopening: %+v", name, got)
		}
	}

	if err := again.Save(); err != nil {
		t.Fatal(err)
	}

	left, _ := filepath.Glob(filepath.Join(filepath.Dir(s.path), "*"))
	if len(left) != 1 {
		t.Errorf("files left beside the store: %v", left)
	}

	if empty, err := Open(filepath.Join(t.TempDir(), "missing.json")); err != nil || len(empty.Root.Children) != 0 {
		t.Errorf("missing file: %v, %v", empty, err)
	}
}

func TestOpenRejects(t *testing.T) {
	for name, text := range map[string]string{
		"syntax":    `{`,
		"newer":     `{"version": 99, "nodes": []}`,
		"twice":     `{"version": 1, "nodes": [{"id": "a", "kind": "group", "name": "x"}, {"id": "a", "kind": "group", "name": "y"}]}`,
		"no id":     `{"version": 1, "nodes": [{"kind": "group", "name": "x"}]}`,
		"kind":      `{"version": 1, "nodes": [{"id": "a", "kind": "other", "name": "x"}]}`,
		"null node": `{"version": 1, "nodes": [null]}`,
		"children":  `{"version": 1, "nodes": [{"id": "a", "kind": "connection", "name": "x", "children": [{"id": "b", "kind": "group", "name": "y"}]}]}`,
	} {
		path := filepath.Join(t.TempDir(), "c.json")
		os.WriteFile(path, []byte(text), 0o600)

		if _, err := Open(path); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMoveRemove(t *testing.T) {
	s, n := sample(t)

	if err := s.Move(n["lab"], n["old"], 0); !errors.Is(err, ErrCycle) {
		t.Errorf("into its own group: %v", err)
	}

	if err := s.Move(n["web"], n["win"], 0); !errors.Is(err, ErrNotGroup) {
		t.Errorf("into a connection: %v", err)
	}

	if err := s.Add(n["web"], &Node{Kind: Connection, Name: "x"}); !errors.Is(err, ErrNotGroup) {
		t.Errorf("add to a connection: %v", err)
	}

	if err := s.Move(n["win"], s.Root, 0); err != nil {
		t.Fatal(err)
	}

	if s.Root.Children[0] != n["win"] || len(n["old"].Children) != 1 || n["win"].Parent() != s.Root {
		t.Errorf("after the move: %+v", s.Root.Children)
	}

	if got := n["win"].Resolve().User; got != "milan" {
		t.Errorf("user after the move: %q", got)
	}

	if err := s.Move(n["old"], n["lab"], 2); err != nil || n["lab"].Children[1] != n["old"] || len(n["lab"].Children) != 2 {
		t.Errorf("reorder inside a group: %v, %+v", err, n["lab"].Children)
	}

	if err := s.Remove(n["lab"]); err != nil {
		t.Fatal(err)
	}

	for _, gone := range []string{"lab", "old", "web", "switch"} {
		if s.Find(n[gone].ID) != nil {
			t.Errorf("%s is still found", gone)
		}
	}

	if s.Find(n["win"].ID) == nil || len(s.Root.Children) != 1 {
		t.Errorf("after the removal: %+v", s.Root.Children)
	}

	if err := s.Remove(n["lab"]); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing twice: %v", err)
	}
}

func TestAuthAndJumps(t *testing.T) {
	s, n := sample(t)

	n["lab"].Password = Keyring
	n["lab"].Key = "/keys/lab"
	n["lab"].Agent = Off
	n["old"].Password = Ask
	n["win"].Password = Keyring

	if got := n["web"].Resolve(); got.Key != "/keys/lab" || got.Agent != Off || got.Password != Keyring {
		t.Errorf("web: %+v", got)
	}

	for name, want := range map[string]*Node{"web": n["lab"], "switch": nil, "win": n["win"], "lab": n["lab"]} {
		if got := n[name].PasswordOwner(); got != want {
			t.Errorf("password owner of %s: %v", name, got)
		}
	}

	bastion := &Node{Kind: Connection, Name: "bastion", Settings: Settings{Host: "bastion.example"}}
	inner := &Node{Kind: Connection, Name: "inner", Settings: Settings{Host: "inner.example"}}
	s.Add(s.Root, bastion)
	s.Add(s.Root, inner)

	inner.Jump = bastion.ID
	n["lab"].Jump = inner.ID
	n["switch"].Jump = None

	if got, err := s.Jumps(n["web"]); err != nil || len(got) != 2 || got[0] != bastion || got[1] != inner {
		t.Errorf("jumps of web: %v, %v", got, err)
	}

	if got, err := s.Jumps(n["switch"]); err != nil || len(got) != 0 {
		t.Errorf("jumps of switch: %v, %v", got, err)
	}

	bastion.Jump = inner.ID
	if _, err := s.Jumps(n["web"]); !errors.Is(err, ErrJump) {
		t.Errorf("cycle: %v", err)
	}

	bastion.Jump = "missing"
	if _, err := s.Jumps(n["web"]); !errors.Is(err, ErrJump) {
		t.Errorf("missing jump host: %v", err)
	}

	bastion.Jump = n["win"].ID
	if _, err := s.Jumps(n["web"]); !errors.Is(err, ErrJump) {
		t.Errorf("jump through an RDP connection: %v", err)
	}

	count := 0
	s.Root.Walk(func(*Node) { count++ })

	if count != 7 {
		t.Errorf("walked %d nodes", count)
	}
}
