// Package sshconfig reads OpenSSH client configuration files.
package sshconfig

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const maxDepth = 16

var repeated = map[string]bool{
	"identityfile": true, "certificatefile": true, "localforward": true, "remoteforward": true,
	"dynamicforward": true, "sendenv": true, "setenv": true,
}

type condition struct {
	kind     string
	patterns []string
	negate   bool
}

type option struct {
	key   string
	value string
	conds []condition
}

// Config is a parsed configuration.
type Config struct {
	options []option
	hosts   []string
	// Skipped lists the Match criteria this package cannot evaluate; their blocks never apply.
	Skipped []string

	home  string
	user  string
	final bool
}

// Options are the values that apply to one host.
type Options struct {
	values map[string][]string
	// Host is the name the options were looked up for.
	Host string
}

// Get returns the first value of a keyword, or "".
func (o Options) Get(key string) string {
	if v := o.values[strings.ToLower(key)]; len(v) > 0 {
		return v[0]
	}

	return ""
}

// All returns every value of a keyword that can be given more than once.
func (o Options) All(key string) []string {
	return o.values[strings.ToLower(key)]
}

// Load reads a configuration file and the files it includes; a missing file gives an empty configuration.
func Load(path string) (*Config, error) {
	c := &Config{}

	if u, err := user.Current(); err == nil {
		c.user = u.Username
		c.home = u.HomeDir
	}

	if home, err := os.UserHomeDir(); err == nil {
		c.home = home
	}

	dir := filepath.Dir(path)
	if c.home != "" {
		dir = filepath.Join(c.home, ".ssh")
	}

	err := c.read(path, dir, nil, 0, map[string]bool{})
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}

	return c, err
}

// Parse reads a configuration from r; Include is resolved against dir.
func Parse(r io.Reader, dir, home, userName string) (*Config, error) {
	c := &Config{home: home, user: userName}

	return c, c.parse(r, "input", dir, nil, 0, map[string]bool{})
}

func (c *Config) read(path, dir string, conds []condition, depth int, seen map[string]bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	return c.parse(f, path, dir, conds, depth, seen)
}

func (c *Config) parse(r io.Reader, name, dir string, outer []condition, depth int, seen map[string]bool) error {
	if depth > maxDepth {
		return fmt.Errorf("sshconfig: %s: too many nested Include", name)
	}

	conds := outer
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)

	for number := 1; lines.Scan(); number++ {
		key, args, err := split(lines.Text())
		if err != nil {
			return fmt.Errorf("sshconfig: %s:%d: %w", name, number, err)
		}

		if key == "" {
			continue
		}

		switch key {
		case "host":
			if len(args) == 0 {
				return fmt.Errorf("sshconfig: %s:%d: Host needs a pattern", name, number)
			}

			conds = append(append([]condition{}, outer...), condition{kind: "hostline", patterns: args})

			for _, a := range args {
				if !strings.ContainsAny(a, "*?!") && !contains(c.hosts, a) {
					c.hosts = append(c.hosts, a)
				}
			}
		case "match":
			list, err := c.match(args)
			if err != nil {
				return fmt.Errorf("sshconfig: %s:%d: %w", name, number, err)
			}

			conds = append(append([]condition{}, outer...), list...)
		case "include":
			for _, pattern := range args {
				full, short := localHost()

				pattern = c.expand(pattern, map[byte]string{'d': c.home, 'u': c.user, 'l': full, 'L': short, 'i': strconv.Itoa(os.Getuid())})
				if pattern == "" {
					continue
				}

				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(dir, pattern)
				}

				files, err := filepath.Glob(pattern)
				if err != nil {
					return fmt.Errorf("sshconfig: %s:%d: %w", name, number, err)
				}

				for _, file := range files {
					if err := c.read(file, dir, conds, depth+1, seen); err != nil && !errors.Is(err, os.ErrNotExist) {
						return err
					}
				}
			}
		default:
			if len(args) == 0 {
				return fmt.Errorf("sshconfig: %s:%d: %s needs a value", name, number, key)
			}

			c.options = append(c.options, option{key: key, value: strings.Join(args, " "), conds: conds})
		}
	}

	return lines.Err()
}

func (c *Config) match(args []string) ([]condition, error) {
	var out []condition

	for i := 0; i < len(args); i++ {
		kind := strings.ToLower(args[i])
		negate := strings.HasPrefix(kind, "!")
		kind = strings.TrimPrefix(kind, "!")

		switch kind {
		case "all":
			out = append(out, condition{kind: "all", negate: negate})
		case "canonical":
			out = append(out, condition{kind: "never"})
			c.skip(kind)
		case "final":
			out = append(out, condition{kind: "final", negate: negate})
			c.final = true
		case "host", "originalhost", "user", "localuser":
			i++
			if i >= len(args) {
				return nil, fmt.Errorf("Match %s needs a pattern", kind)
			}

			out = append(out, condition{kind: kind, patterns: strings.Split(args[i], ","), negate: negate})
		case "exec", "localnetwork", "tagged", "command", "version":
			i++
			out = append(out, condition{kind: "never"})
			c.skip(kind)
		default:
			return nil, fmt.Errorf("unknown Match criterion %q", args[i])
		}
	}

	if len(out) == 0 {
		return nil, errors.New("Match needs a criterion")
	}

	return out, nil
}

func (c *Config) skip(kind string) {
	if !contains(c.Skipped, kind) {
		c.Skipped = append(c.Skipped, kind)
	}
}

func contains(list []string, v string) bool {
	return slices.Contains(list, v)
}

func split(line string) (string, []string, error) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", nil, nil
	}

	end := strings.IndexAny(line, " \t=")
	if end < 0 {
		return strings.ToLower(line), nil, nil
	}

	key := strings.ToLower(line[:end])
	rest := strings.TrimLeft(line[end:], " \t")
	rest = strings.TrimLeft(strings.TrimPrefix(rest, "="), " \t")

	var (
		args    []string
		current strings.Builder
		quoted  bool
		started bool
	)

	for i := 0; i < len(rest); i++ {
		ch := rest[i]

		switch {
		case ch == '"':
			quoted = !quoted
			started = true
		case ch == '\\' && i+1 < len(rest) && (rest[i+1] == '"' || rest[i+1] == '\\'):
			current.WriteByte(rest[i+1])
			started = true
			i++
		case !quoted && (ch == ' ' || ch == '\t'):
			if started {
				args = append(args, current.String())
				current.Reset()
				started = false
			}
		case !quoted && ch == '#' && !started:
			i = len(rest)
		default:
			current.WriteByte(ch)
			started = true
		}
	}

	if quoted {
		return "", nil, errors.New("unclosed quote")
	}

	if started {
		args = append(args, current.String())
	}

	return key, args, nil
}

// Match reports if name matches the pattern, where * is any text and ? is one character.
func Match(pattern, name string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '*':
			for len(pattern) > 0 && pattern[0] == '*' {
				pattern = pattern[1:]
			}

			if pattern == "" {
				return true
			}

			for i := 0; i <= len(name); i++ {
				if Match(pattern, name[i:]) {
					return true
				}
			}

			return false
		case '?':
			if name == "" {
				return false
			}
		default:
			if name == "" || pattern[0] != name[0] {
				return false
			}
		}

		pattern, name = pattern[1:], name[1:]
	}

	return name == ""
}

func matchList(patterns []string, name string) bool {
	found := false

	for _, p := range patterns {
		if strings.HasPrefix(p, "!") {
			if Match(p[1:], name) {
				return false
			}

			continue
		}

		found = found || Match(p, name)
	}

	return found
}

type subject struct {
	original string
	host     string
	user     string
	local    string
	final    bool
}

func lower(patterns []string) []string {
	out := make([]string, len(patterns))
	for i, p := range patterns {
		out[i] = strings.ToLower(p)
	}

	return out
}

func (cd condition) holds(s subject) bool {
	var ok bool

	switch cd.kind {
	case "all":
		ok = true
	case "never":
		return false
	case "final":
		ok = s.final
	case "host":
		ok = matchList(lower(cd.patterns), strings.ToLower(s.host))
	case "originalhost":
		ok = matchList(lower(cd.patterns), strings.ToLower(s.original))
	case "hostline":
		ok = matchList(cd.patterns, s.original)
	case "user":
		ok = matchList(cd.patterns, s.user)
	case "localuser":
		ok = matchList(cd.patterns, s.local)
	}

	return ok != cd.negate
}

// Lookup returns the options for a host name as typed by the user; user is the login name given, or "".
func (c *Config) Lookup(host, userName string) Options {
	out := Options{values: map[string][]string{}, Host: host}
	s := subject{original: host, host: host, user: userName, local: c.user}

	if s.user == "" {
		s.user = c.user
	}

	c.pass(&out, &s, userName)

	if c.final {
		s.final = true
		c.pass(&out, &s, userName)
	}

	return out
}

func (c *Config) pass(out *Options, s *subject, userName string) {
	for _, o := range c.options {
		applies := true

		for _, cd := range o.conds {
			applies = applies && cd.holds(*s)
		}

		if !applies {
			continue
		}

		if have := out.values[o.key]; len(have) > 0 && (!repeated[o.key] || slices.Contains(have, o.value)) {
			continue
		}

		if (o.key == "proxyjump" && len(out.values["proxycommand"]) > 0) || (o.key == "proxycommand" && len(out.values["proxyjump"]) > 0) {
			continue
		}

		out.values[o.key] = append(out.values[o.key], o.value)

		switch o.key {
		case "hostname":
			s.host = HostName(*out)
		case "user":
			if userName == "" {
				s.user = out.values[o.key][0]
			}
		}
	}
}

// Hosts returns the host names that have their own Host line, without patterns, in file order.
func (c *Config) Hosts() []string {
	return append([]string{}, c.hosts...)
}

func (c *Config) tilde(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		return filepath.Join(c.home, path[1:])
	}

	return path
}

// HostName returns the name to connect to: the HostName keyword with %h replaced, or the name looked up.
func HostName(o Options) string {
	name := o.Get("hostname")
	if name == "" {
		return strings.ToLower(o.Host)
	}

	name = strings.ReplaceAll(strings.ReplaceAll(name, "%%", "\x00"), "%h", o.Host)

	return strings.ToLower(strings.ReplaceAll(name, "\x00", "%"))
}

// Expand replaces the tokens of ssh_config(5) and ${NAME} environment variables in a value, and a leading ~ by the home directory; it returns "" when a variable is not set.
func (c *Config) Expand(value string, o Options) string {
	host := HostName(o)

	port := o.Get("port")
	if port == "" {
		port = "22"
	}

	remote := o.Get("user")
	if remote == "" {
		remote = c.user
	}

	alias := o.Get("hostkeyalias")
	if alias == "" {
		alias = o.Host
	}

	full, short := localHost()
	jump := o.Get("proxyjump")
	hash := sha1.Sum([]byte(full + host + port + remote + jump))

	return c.expand(value, map[byte]string{
		'h': host, 'n': o.Host, 'p': port, 'r': remote, 'u': c.user, 'd': c.home, 'l': full, 'L': short,
		'i': strconv.Itoa(os.Getuid()), 'j': jump, 'k': alias, 'C': hex.EncodeToString(hash[:]),
	})
}

func localHost() (string, string) {
	full, _ := os.Hostname()
	short, _, _ := strings.Cut(full, ".")

	return full, short
}

func (c *Config) expand(value string, tokens map[byte]string) string {
	var b strings.Builder

	for i := 0; i < len(value); i++ {
		switch {
		case value[i] == '%' && i+1 < len(value):
			i++

			if value[i] == '%' {
				b.WriteByte('%')
			} else if v, ok := tokens[value[i]]; ok {
				b.WriteString(v)
			} else {
				b.WriteByte('%')
				b.WriteByte(value[i])
			}
		case value[i] == '$' && i+1 < len(value) && value[i+1] == '{':
			end := strings.IndexByte(value[i:], '}')
			if end < 0 {
				b.WriteString(value[i:])
				i = len(value)

				continue
			}

			v, ok := os.LookupEnv(value[i+2 : i+end])
			if !ok {
				return ""
			}

			b.WriteString(v)
			i += end
		default:
			b.WriteByte(value[i])
		}
	}

	return c.tilde(b.String())
}
