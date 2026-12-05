package sshconn

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
)

// Forwarding is one running forwarded port.
type Forwarding struct {
	listener net.Listener
	conns    sync.WaitGroup
	ctx      context.Context
	cancel   context.CancelFunc

	mu   sync.Mutex
	open map[net.Conn]struct{}
	done bool
}

// Addr returns the address the forwarding listens on.
func (f *Forwarding) Addr() net.Addr { return f.listener.Addr() }

// Close stops listening and closes the forwarded connections.
func (f *Forwarding) Close() error {
	f.cancel()

	f.mu.Lock()
	f.done = true

	for c := range f.open {
		c.Close()
	}
	f.mu.Unlock()

	err := f.listener.Close()
	f.conns.Wait()

	return err
}

func (f *Forwarding) track(c net.Conn) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.done {
		c.Close()

		return false
	}

	f.open[c] = struct{}{}

	return true
}

func (f *Forwarding) forget(c net.Conn) {
	f.mu.Lock()
	delete(f.open, c)
	f.mu.Unlock()

	c.Close()
}

func (f *Forwarding) serve(handle func(net.Conn)) {
	f.conns.Go(func() {
		for {
			conn, err := f.listener.Accept()
			if err != nil {
				return
			}

			if !f.track(conn) {
				return
			}

			f.conns.Go(func() {
				defer f.forget(conn)

				handle(conn)
			})
		}
	})
}

func (f *Forwarding) pipe(a net.Conn, dial func(ctx context.Context) (net.Conn, error)) {
	b, err := dial(f.ctx)
	if err != nil {
		return
	}

	if !f.track(b) {
		return
	}
	defer f.forget(b)

	done := make(chan struct{}, 2)

	go func() {
		io.Copy(b, a)
		halfClose(b)
		done <- struct{}{}
	}()

	go func() {
		io.Copy(a, b)
		halfClose(a)
		done <- struct{}{}
	}()

	<-done
	<-done
}

func halfClose(c net.Conn) {
	if w, ok := c.(interface{ CloseWrite() error }); ok {
		w.CloseWrite()
	} else {
		c.Close()
	}
}

func forwarding(l net.Listener) *Forwarding {
	ctx, cancel := context.WithCancel(context.Background())

	return &Forwarding{listener: l, open: map[net.Conn]struct{}{}, ctx: ctx, cancel: cancel}
}

// Local listens on this computer and sends each connection to target as seen from the server.
func (c *Client) Local(ctx context.Context, listen, target string) (*Forwarding, error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listen)
	if err != nil {
		return nil, err
	}

	f := forwarding(l)
	f.serve(func(conn net.Conn) {
		f.pipe(conn, func(ctx context.Context) (net.Conn, error) { return c.DialContext(ctx, "tcp", target) })
	})

	return f, nil
}

// Remote asks the server to listen and sends each connection to target as seen from this computer.
func (c *Client) Remote(listen, target string) (*Forwarding, error) {
	l, err := c.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}

	f := forwarding(l)
	f.serve(func(conn net.Conn) {
		f.pipe(conn, func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", target)
		})
	})

	return f, nil
}

// Dynamic listens on this computer as a SOCKS5 proxy whose connections leave from the server.
func (c *Client) Dynamic(ctx context.Context, listen string) (*Forwarding, error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listen)
	if err != nil {
		return nil, err
	}

	f := forwarding(l)
	f.serve(func(conn net.Conn) {
		target, err := socks(conn)
		if err != nil {
			return
		}

		f.pipe(conn, func(ctx context.Context) (net.Conn, error) {
			out, err := c.DialContext(ctx, "tcp", target)
			if err != nil {
				conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})

				return nil, err
			}

			if _, err := conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
				out.Close()

				return nil, err
			}

			return out, nil
		})
	})

	return f, nil
}

const (
	socksVersion = 5
	socksConnect = 1
	socksIPv4    = 1
	socksDomain  = 3
	socksIPv6    = 4
)

func socks(conn net.Conn) (string, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		return "", err
	}

	if head[0] != socksVersion {
		return "", errors.New("sshconn: not a SOCKS5 client")
	}

	methods := make([]byte, head[1])
	if _, err := io.ReadFull(conn, methods); err != nil {
		return "", err
	}

	plain := false

	for _, m := range methods {
		plain = plain || m == 0
	}

	if !plain {
		conn.Write([]byte{socksVersion, 0xff})

		return "", errors.New("sshconn: the SOCKS client wants authentication")
	}

	if _, err := conn.Write([]byte{socksVersion, 0}); err != nil {
		return "", err
	}

	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil {
		return "", err
	}

	if request[0] != socksVersion || request[1] != socksConnect {
		conn.Write([]byte{socksVersion, 7, 0, 1, 0, 0, 0, 0, 0, 0})

		return "", errors.New("sshconn: only CONNECT is supported")
	}

	var host string

	switch request[3] {
	case socksIPv4, socksIPv6:
		size := net.IPv4len
		if request[3] == socksIPv6 {
			size = net.IPv6len
		}

		ip := make([]byte, size)
		if _, err := io.ReadFull(conn, ip); err != nil {
			return "", err
		}

		host = net.IP(ip).String()
	case socksDomain:
		size := make([]byte, 1)
		if _, err := io.ReadFull(conn, size); err != nil {
			return "", err
		}

		name := make([]byte, size[0])
		if _, err := io.ReadFull(conn, name); err != nil {
			return "", err
		}

		host = string(name)
	default:
		conn.Write([]byte{socksVersion, 8, 0, 1, 0, 0, 0, 0, 0, 0})

		return "", fmt.Errorf("sshconn: unknown SOCKS address type %d", request[3])
	}

	port := make([]byte, 2)
	if _, err := io.ReadFull(conn, port); err != nil {
		return "", err
	}

	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port)))), nil
}
