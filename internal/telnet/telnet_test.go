package telnet

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func pair(t *testing.T, options Options) (*Conn, net.Conn) {
	t.Helper()

	client, server := net.Pipe()

	t.Cleanup(func() {
		client.Close()
		server.Close()
	})

	server.SetDeadline(time.Now().Add(5 * time.Second))
	client.SetDeadline(time.Now().Add(5 * time.Second))

	return Client(client, options), server
}

func expect(t *testing.T, server net.Conn, want ...byte) {
	t.Helper()

	got := make([]byte, len(want))
	if _, err := io.ReadFull(server, got); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("server received %v, %v; want %v", got, err, want)
	}
}

func TestNegotiation(t *testing.T) {
	c, server := pair(t, Options{Term: "xterm-256color", Cols: 132, Rows: 43, User: "admin"})

	data := make(chan []byte, 16)

	go func() {
		for {
			buf := make([]byte, 256)

			n, err := c.Read(buf)
			if n > 0 {
				data <- buf[:n]
			}

			if err != nil {
				close(data)

				return
			}
		}
	}()

	server.Write([]byte{iac, do, optTermType})
	expect(t, server, iac, will, optTermType)

	server.Write([]byte{iac, do, optNAWS})
	expect(t, server, iac, will, optNAWS, iac, sb, optNAWS, 0, 132, 0, 43, iac, se)

	server.Write([]byte{iac, do, optNAWS})
	server.Write([]byte{iac, will, optEcho})
	expect(t, server, iac, do, optEcho)

	server.Write([]byte{iac, will, optSGA, iac, do, 34, iac, will, 5})
	expect(t, server, iac, do, optSGA, iac, wont, 34, iac, dont, 5)

	server.Write([]byte{iac, sb, optTermType, subSend, iac, se})
	expect(t, server, append(append([]byte{iac, sb, optTermType, subIs}, "xterm-256color"...), iac, se)...)

	server.Write([]byte{iac, do, optEnviron})
	expect(t, server, iac, will, optEnviron)
	server.Write([]byte{iac, sb, optEnviron, subSend, iac, se})
	expect(t, server, append(append([]byte{iac, sb, optEnviron, subIs, envVar}, "USER\x01admin"...), iac, se)...)

	server.Write([]byte("login: "))

	if got := <-data; string(got) != "login: " {
		t.Errorf("data: %q", got)
	}

	server.Write([]byte{'a', iac})
	server.Write([]byte{iac, 'b', '\r', 0, '\n', '\r', '\n', iac, 241, 'c'})

	var all []byte
	for len(all) < 8 {
		all = append(all, <-data...)
	}

	if !bytes.Equal(all, []byte{'a', iac, 'b', '\r', '\n', '\r', '\n', 'c'}) {
		t.Errorf("data with commands: %v", all)
	}

	go c.Write([]byte{'x', iac, '\r', 'y'})
	expect(t, server, 'x', iac, iac, '\r', 0, 'y')

	go c.Resize(300, 80)
	expect(t, server, iac, sb, optNAWS, 1, 44, 0, 80, iac, se)

	go c.Resize(255, 255)
	expect(t, server, iac, sb, optNAWS, 0, iac, iac, 0, iac, iac, iac, se)

	server.Write([]byte{iac, dont, optNAWS})
	expect(t, server, iac, wont, optNAWS)

	if err := c.Resize(80, 24); err != nil {
		t.Errorf("resize without NAWS: %v", err)
	}

	server.Write([]byte{iac, wont, optEcho})
	expect(t, server, iac, dont, optEcho)

	server.Close()

	for range data {
	}

	if c.Dropped() {
		t.Error("a close by the server counts as a failure")
	}
}

func TestBinaryAndRefusals(t *testing.T) {
	c, server := pair(t, Options{})

	go io.Copy(io.Discard, c)

	server.Write([]byte{iac, do, optEnviron})
	expect(t, server, iac, wont, optEnviron)

	server.Write([]byte{iac, do, optBinary})
	expect(t, server, iac, will, optBinary)

	go c.Write([]byte{'\r', 'z'})
	expect(t, server, '\r', 'z')

	server.Write([]byte{iac, do, optNAWS})
	expect(t, server, iac, will, optNAWS)

	go c.Resize(100, 30)
	expect(t, server, iac, sb, optNAWS, 0, 100, 0, 30, iac, se)

	server.Write([]byte{iac, sb, optTermType, subSend, iac, se})
	expect(t, server, append(append([]byte{iac, sb, optTermType, subIs}, "xterm"...), iac, se)...)
}

func TestOptionsAndSubnegotiation(t *testing.T) {
	c, server := pair(t, Options{Term: "x\xffy", Cols: 70000, Rows: 1, User: "a\xffb"})

	go io.Copy(io.Discard, c)

	server.Write([]byte{iac, dont, optNAWS, iac, wont, optEcho, iac, dont, 5, iac, wont, 5})
	server.Write([]byte{iac, will, optEcho, iac, will, optEcho})
	expect(t, server, iac, do, optEcho)

	server.Write([]byte{iac, will, optSGA})
	expect(t, server, iac, do, optSGA)

	server.Write([]byte{iac, sb, optTermType, subIs, 'v', 't', iac, se, iac, sb, optTermType, iac, se})
	server.Write([]byte{iac, sb, iac, iac, optTermType, subSend, iac, se})
	server.Write([]byte{iac, will, optBinary})
	expect(t, server, iac, do, optBinary)

	server.Write([]byte{iac, sb, optTermType, subSend, iac, se})
	expect(t, server, iac, sb, optTermType, subIs, 'x', iac, iac, 'y', iac, se)

	server.Write([]byte{iac, do, optEnviron})
	expect(t, server, iac, will, optEnviron)
	server.Write([]byte{iac, sb, optEnviron, subSend, iac, se})
	expect(t, server, append(append([]byte{iac, sb, optEnviron, subIs, envVar}, "USER\x01a\xff\xffb"...), iac, se)...)

	server.Write([]byte{iac, do, optNAWS})
	expect(t, server, iac, will, optNAWS, iac, sb, optNAWS, iac, iac, iac, iac, 0, 1, iac, se)

	go c.Resize(0, 24)
	server.Write([]byte{iac, will, optSGA, iac, will, 7})
	expect(t, server, iac, dont, 7)
}

func TestReadEdges(t *testing.T) {
	c, server := pair(t, Options{})

	go server.Write([]byte{'\r', iac, iac, 0, 'x'})

	got := make([]byte, 0, 8)
	for len(got) < 4 {
		buf := make([]byte, 8)

		n, err := c.Read(buf)
		if err != nil {
			t.Fatal(err)
		}

		got = append(got, buf[:n]...)
	}

	if !bytes.Equal(got, []byte{'\r', iac, 0, 'x'}) {
		t.Errorf("NUL after an escaped IAC: %v", got)
	}

	read := make(chan string, 1)

	go func() {
		buf := make([]byte, 8)
		n, _ := c.Read(buf)
		read <- string(buf[:n])
	}()

	server.Write([]byte("y"))

	select {
	case s := <-read:
		if s != "y" {
			t.Errorf("single byte: %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Read waits for more after the buffered data")
	}

	go func() {
		server.Write([]byte{'a', 'b', iac, do})
		server.Close()
	}()

	buf := make([]byte, 8)
	if n, err := c.Read(buf); err != nil || string(buf[:n]) != "ab" {
		t.Errorf("data before a cut command: %q, %v", buf[:n], err)
	}

	if _, err := c.Read(buf); err == nil || c.Dropped() {
		t.Errorf("after the server closed: %v, dropped %v", err, c.Dropped())
	}
}

func TestDropped(t *testing.T) {
	c, _ := pair(t, Options{})

	c.conn.SetReadDeadline(time.Now().Add(10 * time.Millisecond))

	if _, err := c.Read(make([]byte, 8)); err == nil || !c.Dropped() {
		t.Errorf("a failed read: %v, dropped %v", err, c.Dropped())
	}

	c, server := pair(t, Options{})

	go server.Write([]byte{iac})

	c.conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))

	if _, err := c.Read(make([]byte, 8)); err == nil || !c.Dropped() {
		t.Errorf("a read failing inside a command: %v, dropped %v", err, c.Dropped())
	}
}
