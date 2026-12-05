package importer

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gen2brain/veza/internal/expect"
	"github.com/gen2brain/veza/internal/store"
)

const (
	asbruRoot  = "__PAC__ROOT__"
	asbruShell = "__PAC_SHELL__"
	macroName  = 30
)

type asbruFile struct {
	Environments map[string]map[string]any `yaml:"environments"`
}

func text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

func number(v any) int {
	n, _ := strconv.Atoi(strings.TrimSpace(text(v)))

	return n
}

func entries(v any) []map[string]any {
	list, _ := v.([]any)

	var out []map[string]any

	for _, item := range list {
		switch item := item.(type) {
		case map[string]any:
			out = append(out, item)
		case string:
			out = append(out, map[string]any{"txt": item, "command": item})
		}
	}

	return out
}

func asbruProtocol(method string) string {
	method = strings.ToLower(method)

	switch {
	case strings.Contains(method, "sftp"), strings.Contains(method, "ftp"):
		return ""
	case strings.Contains(method, "ssh"):
		return "ssh"
	case strings.Contains(method, "telnet"):
		return "telnet"
	case strings.Contains(method, "vnc"):
		return "vnc"
	case strings.Contains(method, "rdp"), strings.Contains(method, "rdesktop"):
		return "rdp"
	case strings.HasSuffix(method, "cu") || strings.Contains(method, "(cu)"):
		return "serial"
	}

	return ""
}

func commands(v any) string {
	var out []string

	for _, e := range entries(v) {
		if c := strings.TrimSpace(text(e["command"])); c != "" {
			out = append(out, c)
		}
	}

	return strings.Join(out, " && ")
}

func asbruNode(id string, all map[string]map[string]any, seen map[string]bool) *store.Node {
	e, ok := all[id]
	if !ok || seen[id] {
		return nil
	}

	seen[id] = true

	name := text(e["name"])
	if name == "" {
		name = text(e["title"])
	}

	if number(e["_is_group"]) != 0 {
		g := &store.Node{ID: store.NewID(), Kind: store.Group, Name: name}

		children, _ := e["children"].(map[string]any)
		for child := range children {
			if n := asbruNode(child, all, seen); n != nil {
				g.Children = append(g.Children, n)
			}
		}

		sort.SliceStable(g.Children, func(i, j int) bool {
			a, b := g.Children[i], g.Children[j]
			if a.Kind != b.Kind {
				return a.Kind == store.Group
			}

			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		})

		return g
	}

	protocol := asbruProtocol(text(e["method"]))
	if protocol == "" || name == "" {
		return nil
	}

	n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: name}
	n.Protocol = protocol
	n.User = text(e["user"])

	if protocol == "serial" {
		n.Device = text(e["ip"])
	} else {
		n.Host = text(e["ip"])

		if port := number(e["port"]); port != store.DefaultPort(protocol) {
			n.Port = port
		}
	}

	if text(e["auth type"]) == "publickey" {
		n.Key = text(e["public key"])
	}

	for _, rule := range entries(e["expect"]) {
		pattern := text(rule["expect"])
		if pattern == "" || rule["active"] != nil && number(rule["active"]) == 0 {
			continue
		}

		r := expect.Rule{Pattern: pattern, Send: text(rule["send"])}
		if _, err := expect.New([]expect.Rule{r}); err == nil {
			n.Expect = append(n.Expect, r)
		}
	}

	n.Before = commands(e["local before"])
	n.After = commands(e["local after"])

	used := map[string]bool{}

	for _, m := range entries(e["macros"]) {
		body := strings.TrimSpace(text(m["txt"]))
		if body == "" || strings.Contains(body, "\n") {
			continue
		}

		title := body
		if r := []rune(title); len(r) > macroName {
			title = string(r[:macroName])
		}

		if used[title] {
			continue
		}

		used[title] = true
		n.Macros = append(n.Macros, store.Macro{Name: title, Text: body, NoEnter: m["intro"] != nil && number(m["intro"]) == 0})
	}

	return n
}

// Asbru reads the connections of Ásbrú Connection Manager or PAC Manager from their configuration file, usually ~/.config/asbru/asbru.yml or ~/.config/pac/pac.yml.
func Asbru(file string) ([]*store.Node, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	var cfg asbruFile
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("importer: %s: %w", file, err)
	}

	root, ok := cfg.Environments[asbruRoot]
	if !ok || root == nil {
		return nil, fmt.Errorf("importer: %s has no connections tree", file)
	}

	root["_is_group"] = 1

	seen := map[string]bool{asbruShell: true}

	g := asbruNode(asbruRoot, cfg.Environments, seen)
	if g == nil {
		return nil, nil
	}

	return g.Children, nil
}
