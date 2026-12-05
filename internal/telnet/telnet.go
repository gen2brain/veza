// Package telnet is a Telnet client for terminal sessions.
package telnet

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
)

const (
	iac  = 255
	dont = 254
	do   = 253
	wont = 252
	will = 251
	sb   = 250
	se   = 240

	optBinary   = 0
	optEcho     = 1
	optSGA      = 3
	optTermType = 24
	optNAWS     = 31
	optEnviron  = 39

	subIs    = 0
	subSend  = 1
	envVar   = 0
	envValue = 1

	maxSub = 4096
)

// Options describe the terminal of the session.
type Options struct {
	// Term is the terminal type reported to the server.
	Term string
	// Cols and Rows are the size of the terminal.
	Cols, Rows int
	// User is offered as the login name to servers that ask for it.
	User string
}

// Conn is a Telnet session.
type Conn struct {
	conn net.Conn
	r    *bufio.Reader

	mu      sync.Mutex
	options Options
	local   [256]bool
	remote  [256]bool
	lost    bool

	afterCR bool
}

// Dial connects to a Telnet server.
func Dial(ctx context.Context, address string, options Options) (*Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}

	return Client(conn, options), nil
}

// Client runs a Telnet session over an open connection.
func Client(conn net.Conn, options Options) *Conn {
	if options.Term == "" {
		options.Term = "xterm"
	}

	return &Conn{conn: conn, r: bufio.NewReader(conn), options: options}
}

func (c *Conn) offers(option byte) bool {
	switch option {
	case optBinary, optSGA, optTermType, optNAWS:
		return true
	case optEnviron:
		return c.options.User != ""
	}

	return false
}

func accepts(option byte) bool {
	return option == optBinary || option == optEcho || option == optSGA
}

func (c *Conn) send(data ...byte) error {
	_, err := c.conn.Write(data)

	return err
}

func (c *Conn) negotiate(command, option byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch command {
	case do:
		if c.local[option] {
			return nil
		}

		if !c.offers(option) {
			return c.send(iac, wont, option)
		}

		c.local[option] = true

		if err := c.send(iac, will, option); err != nil {
			return err
		}

		if option == optNAWS {
			return c.size()
		}
	case dont:
		if c.local[option] {
			c.local[option] = false

			return c.send(iac, wont, option)
		}
	case will:
		if c.remote[option] {
			return nil
		}

		if !accepts(option) {
			return c.send(iac, dont, option)
		}

		c.remote[option] = true

		return c.send(iac, do, option)
	case wont:
		if c.remote[option] {
			c.remote[option] = false

			return c.send(iac, dont, option)
		}
	}

	return nil
}

func escape(data []byte) []byte {
	return bytes.ReplaceAll(data, []byte{iac}, []byte{iac, iac})
}

func (c *Conn) size() error {
	if !c.local[optNAWS] || c.options.Cols <= 0 || c.options.Rows <= 0 {
		return nil
	}

	size := binary.BigEndian.AppendUint16(nil, uint16(min(c.options.Cols, 65535)))
	size = binary.BigEndian.AppendUint16(size, uint16(min(c.options.Rows, 65535)))

	message := append([]byte{iac, sb, optNAWS}, escape(size)...)

	return c.send(append(message, iac, se)...)
}

func (c *Conn) subnegotiation(data []byte) error {
	if len(data) < 2 || data[1] != subSend {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	switch data[0] {
	case optTermType:
		message := append([]byte{iac, sb, optTermType, subIs}, escape([]byte(c.options.Term))...)

		return c.send(append(message, iac, se)...)
	case optEnviron:
		message := []byte{iac, sb, optEnviron, subIs}

		if c.options.User != "" {
			message = append(message, envVar)
			message = append(message, "USER"...)
			message = append(message, envValue)
			message = append(message, escape([]byte(c.options.User))...)
		}

		return c.send(append(message, iac, se)...)
	}

	return nil
}

func (c *Conn) command() error {
	command, err := c.r.ReadByte()
	if err != nil {
		return err
	}

	switch command {
	case do, dont, will, wont:
		option, err := c.r.ReadByte()
		if err != nil {
			return err
		}

		return c.negotiate(command, option)
	case sb:
		var data []byte

		for {
			b, err := c.r.ReadByte()
			if err != nil {
				return err
			}

			if b != iac {
				if len(data) < maxSub {
					data = append(data, b)
				}

				continue
			}

			next, err := c.r.ReadByte()
			if err != nil {
				return err
			}

			if next == se {
				return c.subnegotiation(data)
			}

			if next == iac && len(data) < maxSub {
				data = append(data, iac)
			}
		}
	}

	return nil
}

// Read returns output of the server with the Telnet commands removed.
func (c *Conn) Read(p []byte) (int, error) {
	n := 0

	for n < len(p) {
		if n > 0 && c.r.Buffered() == 0 {
			break
		}

		b, err := c.r.ReadByte()
		if err != nil {
			if n > 0 {
				return n, nil
			}

			return 0, c.failed(err)
		}

		if b == iac {
			next, err := c.r.Peek(1)
			if err == nil && next[0] == iac {
				c.r.ReadByte()
				p[n] = iac
				n++
				c.afterCR = false

				continue
			}

			if err := c.command(); err != nil {
				c.failed(err)

				if n > 0 {
					return n, nil
				}

				return 0, err
			}

			continue
		}

		if b == 0 && c.afterCR {
			c.afterCR = false

			continue
		}

		c.afterCR = b == '\r'
		p[n] = b
		n++
	}

	return n, nil
}

// Write sends input to the server.
func (c *Conn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]byte, 0, len(p)+8)

	for _, b := range p {
		switch {
		case b == iac:
			out = append(out, iac, iac)
		case b == '\r' && !c.local[optBinary]:
			out = append(out, '\r', 0)
		default:
			out = append(out, b)
		}
	}

	if _, err := c.conn.Write(out); err != nil {
		return 0, err
	}

	return len(p), nil
}

// Resize tells the server the new size of the terminal.
func (c *Conn) Resize(cols, rows int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.options.Cols, c.options.Rows = cols, rows

	return c.size()
}

// Dropped reports if the connection failed, as opposed to being closed by the server.
func (c *Conn) Dropped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.lost
}

func (c *Conn) failed(err error) error {
	if !errors.Is(err, io.EOF) {
		c.mu.Lock()
		c.lost = true
		c.mu.Unlock()
	}

	return err
}

// Close ends the session.
func (c *Conn) Close() error {
	return c.conn.Close()
}
