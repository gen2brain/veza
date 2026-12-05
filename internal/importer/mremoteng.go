package importer

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/gen2brain/veza/internal/store"
)

const (
	mrngDefault       = "mR3m"
	mrngNotProtected  = "ThisIsNotProtected"
	mrngMinIterations = 1000
	mrngMaxIterations = 1000000
)

// ErrMasterPassword is returned by MRemoteNG when the file needs a master password that was not given or is wrong.
var ErrMasterPassword = errors.New("importer: the master password is missing or wrong")

type mrngNode struct {
	Attrs []xml.Attr `xml:",any,attr"`
	Nodes []mrngNode `xml:"Node"`
	Text  string     `xml:",chardata"`

	parent *mrngNode
}

func (n *mrngNode) attr(name string) string {
	for _, a := range n.Attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}

	return ""
}

func (n *mrngNode) inherited(name string, root *mrngNode) string {
	if n.parent != nil && n.parent != root && strings.EqualFold(n.attr("Inherit"+name), "true") {
		return n.parent.inherited(name, root)
	}

	return n.attr(name)
}

func (n *mrngNode) link() {
	for i := range n.Nodes {
		n.Nodes[i].parent = n
		n.Nodes[i].link()
	}
}

type mrngCrypto struct {
	password   string
	iterations int
	gcm        bool
	legacy     bool
}

func latin1(s string) ([]byte, bool) {
	out := make([]byte, 0, len(s))

	for _, r := range s {
		if r > 0xFF {
			return nil, false
		}

		out = append(out, byte(r))
	}

	return out, true
}

func (c mrngCrypto) open(value string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return "", err
	}

	if c.legacy {
		return legacyOpen(data, c.password)
	}

	if !c.gcm || len(data) < 48 {
		return "", errors.New("importer: unsupported mRemoteNG encryption")
	}

	secret, ok := latin1(c.password)
	if !ok {
		return "", ErrMasterPassword
	}

	salt, nonce := data[:16], data[16:32]

	key, err := pbkdf2.Key(sha1.New, string(secret), salt, c.iterations, 32)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCMWithNonceSize(block, 16)
	if err != nil {
		return "", err
	}

	plain, err := gcm.Open(nil, nonce, data[32:], salt)
	if err != nil {
		return "", ErrMasterPassword
	}

	return string(plain), nil
}

func legacyOpen(data []byte, password string) (string, error) {
	if len(data) < 32 || len(data)%aes.BlockSize != 0 {
		return "", errors.New("importer: bad mRemoteNG value")
	}

	key := md5.Sum([]byte(password))

	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}

	plain := make([]byte, len(data)-16)
	cipher.NewCBCDecrypter(block, data[:16]).CryptBlocks(plain, data[16:])

	pad := int(plain[len(plain)-1])
	if pad < 1 || pad > aes.BlockSize || !bytes.Equal(plain[len(plain)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return "", ErrMasterPassword
	}

	return string(plain[:len(plain)-pad]), nil
}

var mrngProtocols = map[string]string{"ssh1": "ssh", "ssh2": "ssh", "telnet": "telnet", "rdp": "rdp", "vnc": "vnc"}

// MRemoteNG reads a connections file of mRemoteNG (confCons.xml); password unlocks a file protected by a master password, and keep receives the passwords that could be decrypted with certainty.
func MRemoteNG(path, password string, keep func(id, password string)) ([]*store.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	if !bytes.Contains(data[:min(len(data), 200)], []byte("<?xml")) {
		plain, err := legacyOpen(mustBase64(data), or(password, mrngDefault))
		if err != nil {
			return nil, err
		}

		data = []byte(plain)
	}

	var root mrngNode
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("importer: %w", err)
	}

	version, _ := strconv.ParseFloat(strings.ReplaceAll(root.attr("ConfVersion"), ",", "."), 64)

	iterations, _ := strconv.Atoi(root.attr("KdfIterations"))
	if iterations < mrngMinIterations {
		iterations = mrngMinIterations
	}

	if iterations > mrngMaxIterations {
		return nil, fmt.Errorf("importer: %d key derivation iterations are more than mRemoteNG uses", iterations)
	}

	c := mrngCrypto{
		password:   mrngDefault,
		iterations: iterations,
		gcm:        strings.EqualFold(or(root.attr("EncryptionEngine"), "AES"), "AES") && strings.EqualFold(or(root.attr("BlockCipherMode"), "GCM"), "GCM"),
		legacy:     version < 2.6,
	}

	if marker := root.attr("Protected"); marker != "" {
		if text, err := c.open(marker); err != nil || text != mrngNotProtected {
			if password == "" {
				return nil, ErrMasterPassword
			}

			c.password = password
			if _, err := c.open(marker); err != nil {
				return nil, ErrMasterPassword
			}
		}
	}

	if strings.EqualFold(root.attr("FullFileEncryption"), "true") && !c.legacy {
		plain, err := c.open(root.Text)
		if err != nil {
			return nil, err
		}

		var inner mrngNode
		if err := xml.Unmarshal([]byte("<x>"+plain+"</x>"), &inner); err != nil {
			return nil, fmt.Errorf("importer: %w", err)
		}

		root.Nodes = inner.Nodes
	}

	root.link()

	verified := c.gcm && !c.legacy && !strings.EqualFold(root.attr("KeyProtection"), "Dpapi") && root.attr("Protected") != ""

	var walk func(parent *mrngNode) []*store.Node

	walk = func(parent *mrngNode) []*store.Node {
		var out []*store.Node

		for i := range parent.Nodes {
			x := &parent.Nodes[i]

			if strings.EqualFold(x.attr("Type"), "Container") {
				if children := walk(x); len(children) > 0 {
					out = append(out, &store.Node{ID: store.NewID(), Kind: store.Group, Name: x.attr("Name"), Children: children})
				}

				continue
			}

			protocol, ok := mrngProtocols[strings.ToLower(or(x.inherited("Protocol", &root), "RDP"))]
			if !ok || x.attr("Hostname") == "" {
				continue
			}

			n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: x.attr("Name")}
			n.Protocol = protocol
			n.Host = x.attr("Hostname")
			n.User = x.inherited("Username", &root)

			if protocol == "rdp" {
				n.Domain = x.inherited("Domain", &root)
			}

			if port, _ := strconv.Atoi(x.inherited("Port", &root)); port > 0 && port < 65536 && port != store.DefaultPort(protocol) {
				n.Port = port
			}

			if secret := x.inherited("Password", &root); verified && keep != nil && secret != "" {
				if plain, err := c.open(secret); err == nil && plain != "" {
					keep(n.ID, plain)
				}
			}

			out = append(out, n)
		}

		return out
	}

	return walk(&root), nil
}

func mustBase64(data []byte) []byte {
	out, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))

	return out
}

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}
