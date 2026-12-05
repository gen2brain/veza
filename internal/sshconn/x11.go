package sshconn

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

const cookieName = "MIT-MAGIC-COOKIE-1"

type display struct {
	network string
	address string
	number  string
	screen  uint32
}

func parseDisplay(value string) (display, error) {
	i := strings.LastIndex(value, ":")
	if i < 0 || i == len(value)-1 {
		return display{}, fmt.Errorf("sshconn: no usable DISPLAY (%q)", value)
	}

	host := value[:i]
	number, screen, _ := strings.Cut(value[i+1:], ".")

	n, err := strconv.Atoi(number)
	if err != nil || n < 0 {
		return display{}, fmt.Errorf("sshconn: no usable DISPLAY (%q)", value)
	}

	d := display{number: number}

	if s, err := strconv.Atoi(screen); err == nil && s >= 0 {
		d.screen = uint32(s)
	}

	switch {
	case host == "" || host == "unix":
		d.network, d.address = "unix", "/tmp/.X11-unix/X"+number
	case strings.HasPrefix(host, "/"):
		d.network, d.address = "unix", host+":"+number
	default:
		d.network, d.address = "tcp", net.JoinHostPort(host, strconv.Itoa(6000+n))
	}

	return d, nil
}

func xauthority(file, number string) ([]byte, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	field := func() ([]byte, bool) {
		if len(data) < 2 {
			return nil, false
		}

		n := int(binary.BigEndian.Uint16(data))
		if len(data) < 2+n {
			return nil, false
		}

		value := data[2 : 2+n]
		data = data[2+n:]

		return value, true
	}

	for len(data) >= 2 {
		data = data[2:]

		_, ok1 := field()
		num, ok2 := field()
		name, ok3 := field()
		cookie, ok4 := field()

		if !ok1 || !ok2 || !ok3 || !ok4 {
			break
		}

		if string(name) == cookieName && (string(num) == number || len(num) == 0) {
			return cookie, nil
		}
	}

	return nil, fmt.Errorf("sshconn: %s has no cookie for display %s", file, number)
}

type x11 struct {
	fake []byte
	real []byte
	dial func() (net.Conn, error)
}

func localX11() (*x11, uint32, error) {
	d, err := parseDisplay(os.Getenv("DISPLAY"))
	if err != nil {
		return nil, 0, err
	}

	file := os.Getenv("XAUTHORITY")
	if file == "" {
		home, _ := os.UserHomeDir()
		file = filepath.Join(home, ".Xauthority")
	}

	real, err := xauthority(file, d.number)
	if err != nil {
		return nil, 0, err
	}

	fake := make([]byte, len(real))
	if _, err := rand.Read(fake); err != nil {
		return nil, 0, err
	}

	return &x11{fake: fake, real: real, dial: func() (net.Conn, error) { return net.Dial(d.network, d.address) }}, d.screen, nil
}

func pad(n int) int { return (n + 3) &^ 3 }

func (x *x11) serve(channel ssh.Channel) error {
	defer channel.Close()

	head := make([]byte, 12)
	if _, err := io.ReadFull(channel, head); err != nil {
		return err
	}

	var order binary.ByteOrder = binary.BigEndian
	if head[0] == 'l' {
		order = binary.LittleEndian
	} else if head[0] != 'B' {
		return errors.New("sshconn: not an X11 connection")
	}

	nameLen, dataLen := int(order.Uint16(head[6:])), int(order.Uint16(head[8:]))

	auth := make([]byte, pad(nameLen)+pad(dataLen))
	if _, err := io.ReadFull(channel, auth); err != nil {
		return err
	}

	if string(auth[:nameLen]) != cookieName || !bytes.Equal(auth[pad(nameLen):pad(nameLen)+dataLen], x.fake) {
		return errors.New("sshconn: X11 connection with a wrong cookie")
	}

	conn, err := x.dial()
	if err != nil {
		return err
	}

	defer conn.Close()

	order.PutUint16(head[6:], uint16(len(cookieName)))
	order.PutUint16(head[8:], uint16(len(x.real)))

	setup := append(head, make([]byte, pad(len(cookieName))+pad(len(x.real)))...)
	copy(setup[12:], cookieName)
	copy(setup[12+pad(len(cookieName)):], x.real)

	if _, err := conn.Write(setup); err != nil {
		return err
	}

	go func() {
		io.Copy(conn, channel)
		conn.Close()
	}()

	io.Copy(channel, conn)

	return nil
}

func (c *Client) forwardX11(session *ssh.Session) error {
	if c.x11 == nil {
		x, screen, err := c.x11Setup()
		if err != nil {
			return err
		}

		c.x11, c.x11Screen = x, screen

		channels := c.HandleChannelOpen("x11")
		if channels == nil {
			return errors.New("sshconn: X11 forwarding is already set up")
		}

		go func() {
			for request := range channels {
				channel, requests, err := request.Accept()
				if err != nil {
					continue
				}

				go ssh.DiscardRequests(requests)
				go x.serve(channel)
			}
		}()
	}

	payload := struct {
		Single   bool
		Protocol string
		Cookie   string
		Screen   uint32
	}{false, cookieName, hex.EncodeToString(c.x11.fake), c.x11Screen}

	ok, err := session.SendRequest("x11-req", true, ssh.Marshal(&payload))
	if err != nil {
		return err
	}

	if !ok {
		return errors.New("sshconn: the server refused X11 forwarding")
	}

	return nil
}
