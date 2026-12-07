package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

	for name, node := range n {
		if node.Kind != Connection || node.Port != 0 {
			continue
		}

		r := node.Resolve()
		if got := node.Parent().ChildPort(r.Protocol); got != r.Port {
			t.Errorf("%s: the port hint %d, the port used %d", name, got, r.Port)
		}

		if got := node.Parent().ChildPort("vnc"); node.Parent().Port == 0 && got != 5900 {
			t.Errorf("%s: a VNC port hint of %d", name, got)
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

	if info, err := os.Stat(s.path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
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

	for f, want := range map[Forward]string{
		{Local, "127.0.0.1:8080", "intranet:80"}:  "L 8080:intranet:80",
		{Local, "localhost:8080", "intranet:80"}:  "L localhost:8080:intranet:80",
		{Remote, "0.0.0.0:2222", "localhost:22"}:  "R 0.0.0.0:2222:localhost:22",
		{Dynamic, "127.0.0.1:1080", ""}:           "D 1080",
		{Local, "127.0.0.1:1", "[fe80::1]:65535"}: "L 1:[fe80::1]:65535",
	} {
		if got := f.String(); got != want {
			t.Errorf("%+v written as %q, want %q", f, got, want)
		}
	}

	for _, text := range []string{"L 8080:host:65536", "L 65536:host:80", "L [::1]x:80:h:1", "-D [::1]1080"} {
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
	text := "(?i)login:\\s*$ => admin\r\nassword: => <PASS>\n\n[>#] $ => q\\c\nMore => "

	rules, err := ParseExpect(text)
	if err != nil || len(rules) != 4 || rules[0].Pattern != `(?i)login:\s*$` || rules[0].Send != "admin" || rules[1].Send != "<PASS>" ||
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
	macros, err := ParseMacros("uptime => uptime\r\n\nsudo => sudo -i\npage => q\\c\nindent =>   ls")
	if err != nil || len(macros) != 4 || macros[0].Text != "uptime" || macros[3].Text != "  ls" || macros[1].Text != "sudo -i" || !macros[2].NoEnter || macros[2].Text != "q" {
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
	group := &Node{Kind: Group, Name: "g", Macros: []Macro{{Name: "a", Text: "outer"}, {Name: "b", Text: "kept"}}, Settings: Settings{Cluster: "lab", Scheme: "Nord", Font: "Hack, 14", Backspace: "bs", TabTitle: "<NAME>", Sound: "off"}}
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

	if got := leaf.Resolve(); got.Scheme != "Nord" || got.Font != "Hack, 14" || got.Backspace != "bs" || got.TabTitle != "<NAME>" || got.Sound != "off" {
		t.Errorf("terminal of the group: %+v", got)
	}

	leaf.Scheme, leaf.Font = "Tango", "Hack, 9"

	if got := leaf.Resolve(); got.Scheme != "Tango" || got.Font != "Hack, 9" {
		t.Errorf("terminal of the connection: %+v", got)
	}
}

func TestInheritAll(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "c.json"))
	outer := &Node{Kind: Group, Name: "outer", Settings: Settings{
		Protocol: "serial", Port: 7000, User: "u", Key: "/k", Agent: Off, ForwardX11: On, ForwardAgent: On, Password: KeePass,
		Entry: "e1", Jump: None, ProxyCommand: "nc %h %p", Legacy: On, Reconnect: On, Log: On, Cluster: "c", Domain: "D",
		ViewOnly: On, Baud: 9600, Framing: "7E1", Scheme: "s", Font: "f, 9", Backspace: "bs", TabTitle: "t", Sound: Off,
	}}
	inner := &Node{Kind: Group, Name: "inner"}
	leaf := &Node{Kind: Connection, Name: "leaf", Settings: Settings{Host: "h", Device: "/dev/ttyS0"}}

	for _, step := range []struct{ parent, n *Node }{{s.Root, outer}, {outer, inner}, {inner, leaf}} {
		if err := s.Add(step.parent, step.n); err != nil {
			t.Fatal(err)
		}
	}

	want := outer.Settings
	want.Host, want.Device = "h", "/dev/ttyS0"

	if got := leaf.Inherit(); got != want {
		t.Errorf("inherited:\n%+v\nwant\n%+v", got, want)
	}

	want.Jump = ""
	if got := leaf.Resolve(); got != want {
		t.Errorf("resolved:\n%+v\nwant\n%+v", got, want)
	}

	leaf.Password = Ask

	if got := leaf.Inherit(); got.Password != Ask || got.Entry != "" {
		t.Errorf("the entry came with a password the connection does not use: %q %q", got.Password, got.Entry)
	}

	if leaf.PasswordOwner() != nil {
		t.Error("an asked password has an owner")
	}

	leaf.Password = ""
	s.Root.Password = Keyring

	if leaf.PasswordOwner() != nil {
		t.Error("a KeePass password has an owner in the keyring")
	}
}

func TestInsertAndOrder(t *testing.T) {
	s, n := sample(t)

	first := &Node{Kind: Connection, Name: "first"}
	if err := s.Insert(n["lab"], -5, first); err != nil || n["lab"].Children[0] != first {
		t.Errorf("negative position: %v, %+v", err, n["lab"].Children)
	}

	if err := s.Insert(n["lab"], 0, &Node{ID: first.ID, Kind: Connection}); err == nil || len(n["lab"].Children) != 3 {
		t.Errorf("an identifier used twice: %v", err)
	}

	for name, bad := range map[string]*Node{
		"a child with a used identifier": {ID: "fresh1", Kind: Group, Children: []*Node{{ID: "fresh2", Kind: Connection}, {ID: first.ID, Kind: Connection}}},
		"a child without an identifier":  {ID: "fresh1", Kind: Group, Children: []*Node{{ID: "fresh2", Kind: Connection}, {Kind: Connection}}},
		"a connection with children":     {ID: "fresh1", Kind: Connection, Children: []*Node{{ID: "fresh2", Kind: Connection}}},
	} {
		if err := s.Insert(n["lab"], 0, bad); err == nil {
			t.Errorf("%s was inserted", name)
		}

		if len(n["lab"].Children) != 3 || s.Find("fresh1") != nil || s.Find("fresh2") != nil || s.Find(first.ID) != first {
			t.Errorf("%s left the tree changed: %+v", name, n["lab"].Children)
		}
	}

	if err := s.Move(n["old"], n["lab"], 3); err != nil || n["lab"].Children[2] != n["old"] {
		t.Errorf("move forward to the end: %v, %+v", err, n["lab"].Children)
	}

	if err := s.Move(first, n["lab"], 1); err != nil {
		t.Fatal(err)
	}

	if got := n["lab"].Children; len(got) != 3 || got[0] != first || got[1] != n["web"] || got[2] != n["old"] {
		t.Errorf("move to the position after itself is no move: %+v", got)
	}

	if err := s.Move(first, n["lab"], 2); err != nil {
		t.Fatal(err)
	}

	if got := n["lab"].Children; got[0] != n["web"] || got[1] != first || got[2] != n["old"] {
		t.Errorf("move one forward: %+v", got)
	}

	if err := s.Remove(s.Root); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing the root: %v", err)
	}

	gone := n["switch"]
	s.Remove(gone)

	if err := s.Move(gone, s.Root, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("moving a removed node: %v", err)
	}

	stray := &Node{ID: "stray", Kind: Connection, parent: n["lab"]}
	if err := s.Remove(stray); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing a node of no store: %v", err)
	}

	if err := s.Move(stray, s.Root, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("moving a node of no store: %v", err)
	}

	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte(`{"version": 2, "nodes": []}`), 0o600)

	if _, err := Open(path); err == nil {
		t.Error("a file of the next version was accepted")
	}

	os.WriteFile(path, []byte(`{"version": 1, "nodes": []}`), 0o600)

	if _, err := Open(path); err != nil {
		t.Errorf("this version: %v", err)
	}
}
