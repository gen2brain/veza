package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gen2brain/veza/internal/expect"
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
		"web":    {Protocol: "ssh", Host: "web.example", Port: 22, User: "admin", Agent: On, Password: Ask, Legacy: Off, Reconnect: Off, Log: Off, ViewOnly: Off, ForwardAgent: Off, ForwardX11: Off, Sound: On},
		"switch": {Protocol: "telnet", Host: "10.0.0.2", Port: 2323, User: "admin", Agent: On, Password: Ask, Legacy: Off, Reconnect: Off, Log: Off, ViewOnly: Off, ForwardAgent: Off, ForwardX11: Off, Sound: On},
		"win":    {Protocol: "rdp", Host: "win.example", Port: 3389, User: "milan", Agent: On, Password: Ask, Legacy: Off, Reconnect: Off, Log: Off, ViewOnly: Off, ForwardAgent: Off, ForwardX11: Off, Sound: On},
		"old":    {Protocol: "telnet", Port: 2323, User: "admin", Agent: On, Password: Ask, Legacy: Off, Reconnect: Off, Log: Off, ViewOnly: Off, ForwardAgent: Off, ForwardX11: Off, Sound: On},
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

	n["lab"].ProxyCommand = "nc -X 5 -x proxy:1080 %h %p"
	n["switch"].ProxyCommand = "NONE"

	if got := n["web"].Resolve().Defaults().ProxyCommand; got != "nc -X 5 -x proxy:1080 %h %p" {
		t.Errorf("proxy command of web: %q", got)
	}

	if got := n["switch"].Resolve().Defaults().ProxyCommand; got != "" {
		t.Errorf("proxy command of switch, set to none: %q", got)
	}

	count := 0
	s.Root.Walk(func(*Node) { count++ })

	if count != 7 {
		t.Errorf("walked %d nodes", count)
	}
}

func TestForwards(t *testing.T) {
	for text, want := range map[string]Forward{
		"L 8080:intranet:80":         {Local, "127.0.0.1:8080", "intranet:80"},
		"-L8080:intranet:80":         {Local, "127.0.0.1:8080", "intranet:80"},
		"l 0.0.0.0:8080:intranet:80": {Local, "0.0.0.0:8080", "intranet:80"},
		"L *:8080:intranet:80":       {Local, "0.0.0.0:8080", "intranet:80"},
		"L :8080:intranet:80":        {Local, "0.0.0.0:8080", "intranet:80"},
		"R 2222:localhost:22":        {Remote, "127.0.0.1:2222", "localhost:22"},
		"D 1080":                     {Dynamic, "127.0.0.1:1080", ""},
		"-D [::1]:1080":              {Dynamic, "[::1]:1080", ""},
		"L [::1]:8080:[fe80::1]:80":  {Local, "[::1]:8080", "[fe80::1]:80"},
	} {
		got, err := ParseForward(text)
		if err != nil || got != want {
			t.Errorf("%q: %+v, %v", text, got, err)

			continue
		}

		again, err := ParseForward(got.String())
		if err != nil || again != want {
			t.Errorf("%q written as %q reads back as %+v, %v", text, got.String(), again, err)
		}
	}

	for _, text := range []string{"", "L", "X 80:a:80", "L 80", "L 80:host", "L 0:host:80", "L 80:host:99999", "D 80:host:80", "L a:b:c:d:e", "L [::1:80:h:1", "L 80:host:80 extra", "L 80::80"} {
		if got, err := ParseForward(text); err == nil {
			t.Errorf("%q accepted as %+v", text, got)
		}
	}

	list, err := ParseForwards("L 8080:a:80\n\n  D 1080  \n")
	if err != nil || len(list) != 2 || list[1].Kind != Dynamic {
		t.Errorf("list: %+v, %v", list, err)
	}

	if _, err := ParseForwards("L 8080:a:80\nnonsense"); err == nil {
		t.Error("a bad line was accepted")
	}

	s, n := sample(t)
	n["web"].Forwards = list

	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(s.path)
	if err != nil || !reflect.DeepEqual(again.Find(n["web"].ID).Forwards, list) {
		t.Errorf("forwards after reopening: %+v, %v", again.Find(n["web"].ID).Forwards, err)
	}
}

func TestVolatile(t *testing.T) {
	s, n := sample(t)

	group := &Node{Kind: Group, Name: "from a file", Volatile: true}
	s.Add(s.Root, group)
	s.Add(group, &Node{ID: "v1", Kind: Connection, Name: "alias", Settings: Settings{Host: "alias"}})
	s.Add(n["lab"], &Node{ID: "v2", Kind: Connection, Name: "temporary", Volatile: true})

	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}

	if again.Find("v1") != nil || again.Find("v2") != nil || again.Find(group.ID) != nil {
		t.Error("volatile nodes were saved")
	}

	if again.Find(n["web"].ID) == nil || len(again.Find(n["lab"].ID).Children) != 2 {
		t.Errorf("lasting nodes were lost: %+v", again.Find(n["lab"].ID))
	}

	if s.Find("v2") == nil || len(n["lab"].Children) != 3 {
		t.Error("saving changed the tree in memory")
	}

	if got := n["web"].Inherit(); got.Port != 0 || got.Protocol != "" || got.User != "admin" || got.Agent != "" {
		t.Errorf("inherited values of web: %+v", got)
	}
}

func TestExpectText(t *testing.T) {
	text := "(?i)login:\\s*$ => admin\nassword: => <PASS>\n\n[>#] $ => q\\c\nMore => "

	rules, err := ParseExpect(text)
	if err != nil || len(rules) != 4 || rules[0].Pattern != `(?i)login:\s*$` || rules[1].Send != "<PASS>" ||
		!rules[2].NoEnter || rules[2].Send != "q" || rules[3].Send != "" || rules[3].NoEnter {
		t.Fatalf("rules: %+v, %v", rules, err)
	}

	again, err := ParseExpect(FormatExpect(rules))
	if err != nil || !reflect.DeepEqual(again, rules) {
		t.Errorf("written and read back: %+v, %v", again, err)
	}

	for _, bad := range []string{"no arrow here", " => text", "( => x"} {
		if _, err := ParseExpect(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAutomation(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "c.json"))
	group := &Node{Kind: Group, Name: "g", Before: "outer", Expect: []expect.Rule{{Pattern: "a", Send: "b"}}}
	inner := &Node{Kind: Group, Name: "i", After: "inner"}
	plain := &Node{Kind: Connection, Name: "plain"}
	own := &Node{Kind: Connection, Name: "own", Before: "mine", Expect: []expect.Rule{{Pattern: "x", Send: "y"}}}

	for _, step := range []struct{ parent, n *Node }{{s.Root, group}, {group, inner}, {inner, plain}, {inner, own}} {
		if err := s.Add(step.parent, step.n); err != nil {
			t.Fatal(err)
		}
	}

	rules, before, after := plain.Automation()
	if len(rules) != 1 || rules[0].Pattern != "a" || before != "outer" || after != "inner" {
		t.Fatalf("inherited: %v %q %q", rules, before, after)
	}

	inner.NoExpect = true

	if rules, _, _ := plain.Automation(); rules == nil || len(rules) != 0 {
		t.Errorf("rules switched off in the group: %v", rules)
	}

	inner.NoExpect = false

	if rules, _, _ := inner.Parent().Parent().Automation(); rules != nil {
		t.Errorf("undecided rules: %v", rules)
	}

	rules, before, after = own.Automation()
	if len(rules) != 1 || rules[0].Pattern != "x" || before != "mine" || after != "inner" {
		t.Fatalf("own: %v %q %q", rules, before, after)
	}

	group.BeforeKeep, group.BeforeWait = true, 5
	inner.BeforeWait = 9

	if keep, wait := plain.BeforeOptions(); !keep || wait != 5 {
		t.Errorf("options of the inherited Before: %v %d", keep, wait)
	}

	if keep, wait := own.BeforeOptions(); keep || wait != 0 {
		t.Errorf("options of the own Before: %v %d", keep, wait)
	}

	if keep, wait := s.Root.BeforeOptions(); keep || wait != 0 {
		t.Errorf("no Before: %v %d", keep, wait)
	}
}

func TestMacros(t *testing.T) {
	macros, err := ParseMacros("uptime => uptime\n\nsudo => sudo -i\npage => q\\c")
	if err != nil || len(macros) != 3 || macros[1].Text != "sudo -i" || !macros[2].NoEnter || macros[2].Text != "q" {
		t.Fatalf("macros: %+v, %v", macros, err)
	}

	again, err := ParseMacros(FormatMacros(macros))
	if err != nil || !reflect.DeepEqual(again, macros) {
		t.Errorf("written and read back: %+v, %v", again, err)
	}

	for _, bad := range []string{"no arrow", " => text", "name => ", "a => x\na => y"} {
		if _, err := ParseMacros(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}

	s := New(filepath.Join(t.TempDir(), "c.json"))
	group := &Node{Kind: Group, Name: "g", Macros: []Macro{{Name: "a", Text: "outer"}, {Name: "b", Text: "kept"}}, Settings: Settings{Cluster: "lab", Scheme: "Nord", Font: "Hack", FontSize: 14, Backspace: "bs", TabTitle: "<NAME>", Sound: "off"}}
	leaf := &Node{Kind: Connection, Name: "c", Macros: []Macro{{Name: "c", Text: "own"}, {Name: "a", Text: "nearer"}}}

	if err := s.Add(s.Root, group); err != nil {
		t.Fatal(err)
	}

	if err := s.Add(group, leaf); err != nil {
		t.Fatal(err)
	}

	want := []Macro{{Name: "a", Text: "nearer"}, {Name: "b", Text: "kept"}, {Name: "c", Text: "own"}}
	if got := leaf.AllMacros(); !reflect.DeepEqual(got, want) {
		t.Errorf("merged: %+v", got)
	}

	if got := leaf.Resolve().Cluster; got != "lab" {
		t.Errorf("cluster: %q", got)
	}

	if got := leaf.Resolve(); got.Scheme != "Nord" || got.Font != "Hack" || got.FontSize != 14 || got.Backspace != "bs" || got.TabTitle != "<NAME>" || got.Sound != "off" {
		t.Errorf("terminal of the group: %+v", got)
	}

	leaf.Scheme, leaf.FontSize = "Tango", 9

	if got := leaf.Resolve(); got.Scheme != "Tango" || got.Font != "Hack" || got.FontSize != 9 {
		t.Errorf("terminal of the connection: %+v", got)
	}
}
