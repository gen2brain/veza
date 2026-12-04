package importer

import (
	"encoding/xml"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/gen2brain/veza/internal/store"
)

type rdgElement struct {
	XMLName  xml.Name
	Attrs    []xml.Attr   `xml:",any,attr"`
	Children []rdgElement `xml:",any"`
	Text     string       `xml:",chardata"`

	parent *rdgElement
}

func (e *rdgElement) child(name string) *rdgElement {
	for i := range e.Children {
		if strings.EqualFold(e.Children[i].XMLName.Local, name) {
			return &e.Children[i]
		}
	}

	return nil
}

func (e *rdgElement) value(name string) string {
	if c := e.child(name); c != nil {
		return strings.TrimSpace(c.Text)
	}

	return ""
}

func (e *rdgElement) attr(name string) string {
	for _, a := range e.Attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}

	return ""
}

func (e *rdgElement) link() {
	for i := range e.Children {
		e.Children[i].parent = e
		e.Children[i].link()
	}
}

func (e *rdgElement) field(name string) string {
	if p := e.child("properties"); p != nil {
		if v := p.value(name); v != "" {
			return v
		}
	}

	return e.value(name)
}

func (e *rdgElement) setting(name string) *rdgElement {
	for at := e; at != nil; at = at.parent {
		s := at.child(name)
		if s == nil {
			if p := at.child("properties"); p != nil {
				s = p.child(name)
			}
		}

		if s != nil && !strings.EqualFold(s.attr("inherit"), "FromParent") {
			return s
		}
	}

	return nil
}

// RDCMan reads a file of Remote Desktop Connection Manager (.rdg).
func RDCMan(path string) ([]*store.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var root rdgElement
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("importer: %w", err)
	}

	file := root.child("file")
	if !strings.EqualFold(root.XMLName.Local, "RDCMan") || file == nil {
		return nil, fmt.Errorf("importer: %s is not a Remote Desktop Connection Manager file", path)
	}

	root.link()

	profiles := map[string]*rdgElement{}

	if list := file.child("credentialsProfiles"); list != nil {
		for i := range list.Children {
			p := &list.Children[i]
			profiles[p.value("profileName")] = p
		}
	}

	var walk func(e *rdgElement) []*store.Node

	walk = func(e *rdgElement) []*store.Node {
		var out []*store.Node

		for i := range e.Children {
			c := &e.Children[i]

			switch strings.ToLower(c.XMLName.Local) {
			case "group":
				if children := walk(c); len(children) > 0 {
					out = append(out, &store.Node{ID: store.NewID(), Kind: store.Group, Name: c.field("name"), Children: children})
				}
			case "server":
				if n := rdgServer(c, profiles); n != nil {
					out = append(out, n)
				}
			}
		}

		return out
	}

	return walk(file), nil
}

func rdgServer(e *rdgElement, profiles map[string]*rdgElement) *store.Node {
	host := e.field("name")
	if host == "" {
		return nil
	}

	display := e.field("displayName")

	n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: or(display, host)}
	n.Protocol = "rdp"
	n.Host = host

	if c := e.setting("connectionSettings"); c != nil {
		if port, _ := strconv.Atoi(c.value("port")); port > 0 && port < 65536 && port != store.DefaultPort("rdp") {
			n.Port = port
		}
	}

	if creds := e.setting("logonCredentials"); creds != nil {
		if p := creds.child("profileName"); p != nil && strings.EqualFold(p.attr("scope"), "File") {
			creds = profiles[strings.TrimSpace(p.Text)]
		} else if p != nil && strings.EqualFold(p.attr("scope"), "Global") {
			creds = nil
		}

		if creds != nil {
			n.User, n.Domain = creds.value("userName"), creds.value("domain")

			if domain, user, ok := strings.Cut(n.User, `\`); ok {
				n.Domain, n.User = domain, user
			}

			switch strings.ToLower(n.Domain) {
			case "[server]":
				n.Domain = host
			case "[display]":
				n.Domain = or(display, host)
			}
		}
	}

	return n
}
