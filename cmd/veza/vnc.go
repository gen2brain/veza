package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"net"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/jpegn"
	"github.com/gen2brain/rfb"

	"github.com/gen2brain/veza/internal/store"
)

type vncTab struct {
	*display

	cancel context.CancelFunc

	link    sync.Mutex
	conn    *rfb.Conn
	buttons uint8
}

func keysym(key int) (uint32, bool) {
	key = iup.XKeyBase(key)

	switch {
	case key == iup.K_BS || key == iup.K_TAB || key == iup.K_CR:
		return 0xFF00 + uint32(key), true
	case key >= 0x20 && key <= 0xFF:
		return uint32(key), true
	case key >= 0xFF00 && key <= 0xFFFF:
		return uint32(key), true
	case key > 0xFF && key < 0xFF00:
		return 0x01000000 + uint32(key), true
	}

	return 0, false
}

type vncEvent struct {
	sym  uint32
	down bool
}

func vncKeyEvents(key, press int, cmdIsCtrl bool) []vncEvent {
	sym, ok := keysym(key)
	if !ok {
		return nil
	}

	if cmdIsCtrl && iup.IsSysXKey(key) {
		if press != 1 {
			return nil
		}

		return []vncEvent{{iup.K_LCTRL, true}, {sym, true}, {sym, false}, {iup.K_LCTRL, false}}
	}

	return []vncEvent{{sym, press == 1}}
}

func openVNC(n *store.Node) {
	resolved := n.Resolve()

	if resolved.Host == "" {
		iup.MessageError(iup.GetHandle("dlg"), "The connection has no host.")

		return
	}

	hops, err := jumpHops(n)
	if err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return
	}

	if !keepassReady(append(hops, n)...) {
		return
	}

	userName := loginUser(n)
	address := net.JoinHostPort(resolved.Host, strconv.Itoa(resolved.Port))
	ctx, cancel := context.WithCancel(context.Background())

	t := &vncTab{display: newDisplay(n.Name, "Connecting to "+address+"..."), cancel: cancel}
	t.close = cancel
	t.locked.Store(resolved.ViewOnly == store.On)
	t.node = n
	t.lookup = variables(n, resolved.Host, resolved.Port, userName, false)

	if auto, err := automate(n, resolved.Host, resolved.Port, userName); err == nil {
		t.auto = auto
	} else {
		say(err.Error())
	}
	t.compose()
	t.facts = func() [][2]string {
		rows := [][2]string{{"Encryption", "none (VNC without TLS)"}}

		t.input(func(c *rfb.Conn) {
			if c.Secure() {
				rows[0][1] = "TLS"
			}

			w, h := c.Size()
			rows = append(rows, [2]string{"Desktop", fmt.Sprintf("%s, %d x %d", c.Name(), w, h)})
		})

		if len(hops) > 0 {
			rows = append(rows, [2]string{"Through", hops[len(hops)-1].Name})
		}

		return rows
	}
	t.actions = append(t.shots(), action{"View only on or off", func() { t.locked.Store(!t.locked.Load()) }})
	canvas := t.canvas

	canvas.SetCallback("MOTION_CB", iup.MotionFunc(func(_ iup.Ihandle, x, y int, _ string) int {
		x, y = t.remote(x, y)
		t.control(func(c *rfb.Conn) { c.Pointer(x, y, t.buttons) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("BUTTON_CB", iup.ButtonFunc(func(_ iup.Ihandle, button, pressed, x, y int, _ string) int {
		if pressed == 1 {
			t.again()
		}

		bit := uint8(1)

		switch button {
		case iup.BUTTON2:
			bit = 2
		case iup.BUTTON3:
			bit = 4
		}

		x, y = t.remote(x, y)

		if pressed == 1 {
			iup.SetFocus(canvas)
			t.buttons |= bit
		} else {
			t.buttons &^= bit
		}

		t.control(func(c *rfb.Conn) { c.Pointer(x, y, t.buttons) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("WHEEL_CB", iup.WheelFunc(func(_ iup.Ihandle, delta float64, x, y int, _ string) int {
		bit := uint8(8)
		if delta < 0 {
			bit = 16
		}

		x, y = t.remote(x, y)

		t.control(func(c *rfb.Conn) {
			c.Pointer(x, y, t.buttons|bit)
			c.Pointer(x, y, t.buttons)
		})

		return iup.DEFAULT
	}))
	canvas.SetCallback("KEYPRESS_CB", iup.KeyPressFunc(func(_ iup.Ihandle, key, press int) int {
		if press == 1 && iup.XKeyBase(key) == iup.K_CR {
			t.again()
		}

		if leaveKey(key, press) {
			t.control(func(c *rfb.Conn) {
				for _, sym := range []uint32{iup.K_LCTRL, iup.K_RCTRL, iup.K_LALT, iup.K_RALT} {
					c.Key(sym, false)
				}
			})
			leave()

			return iup.IGNORE
		}

		if events := vncKeyEvents(key, press, runtime.GOOS == "darwin"); len(events) > 0 {
			t.control(func(c *rfb.Conn) {
				for _, e := range events {
					c.Key(e.sym, e.down)
				}
			})
		}

		return iup.IGNORE
	}))
	t.session.offer = func() {
		if text, ok := t.copyIn(); ok {
			t.input(func(c *rfb.Conn) { c.SetClipboard(text) })
		}
	}
	grabbing(t.session, canvas, t.session.offer)

	addSession(t.session)

	t.onResize(func() {}, func(width, height int) {
		t.input(func(c *rfb.Conn) { c.SetSize(width, height) })
	})

	known := filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "vnc_hosts.json")

	go t.loop(ctx, resolved.Reconnect == store.On, func() int { return t.run(ctx, n, hops, known, address, userName) })
}

func (t *vncTab) control(f func(c *rfb.Conn)) {
	if !t.locked.Load() {
		t.input(f)
	}
}

func (t *vncTab) input(f func(c *rfb.Conn)) {
	t.link.Lock()
	c := t.conn
	t.link.Unlock()

	if c != nil {
		f(c)
	}
}

func (t *vncTab) run(ctx context.Context, n *store.Node, hops []*store.Node, known, address, userName string) int {
	cfg := &rfb.Config{
		JPEG: func(data []byte) (image.Image, error) {
			return jpegn.Decode(bytes.NewReader(data), &jpegn.Options{ToRGBA: true})
		},
		User: userName,
		Password: func() (string, error) {
			return t.password(func() (string, error) { return nodePassword(n, strings.TrimPrefix(userName+"@"+address, "@"), &t.keep) })
		},
		TLS: &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("the server sent no certificate")
			}

			sum := sha256.Sum256(state.PeerCertificates[0].Raw)

			return trustHost(known, address, hex.EncodeToString(sum[:]))
		}},
	}

	if len(hops) > 0 {
		clients, err := dialHops(ctx, hops, func(text string) { t.say(strings.TrimSpace(text)) }, nil)
		if err != nil {
			t.say(err.Error())

			return displayFailed
		}

		defer closeClients(clients)

		last := clients[len(clients)-1]
		cfg.Dial = func(_ context.Context, network, addr string) (net.Conn, error) { return last.Dial(network, addr) }
		t.say("Connecting to " + address + " through " + hops[len(hops)-1].Name + "...")
	}

	c, err := rfb.Dial(ctx, address, cfg)
	if err != nil {
		switch {
		case ctx.Err() != nil:
		case errors.Is(err, context.Canceled):
			t.say("Canceled.")
		default:
			t.say(err.Error())
		}

		if errors.Is(err, rfb.ErrAuth) {
			t.prove(false)
		}

		return displayFailed
	}

	t.prove(true)
	t.keep.proven()

	typeText := func(text string) error {
		press := func(sym uint32) error {
			if err := c.Key(sym, true); err != nil {
				return err
			}

			return c.Key(sym, false)
		}

		return lines(text, func(r rune) error {
			if r < 0x100 {
				return press(uint32(r))
			}

			return press(0x01000000 | uint32(r))
		}, func() error { return press(0xFF0D) })
	}

	t.mu.Lock()
	t.typeText = typeText
	t.mu.Unlock()

	done := make(chan struct{})
	defer close(done)

	go func() {
		select {
		case <-ctx.Done():
		case <-done:
		}

		c.Close()
	}()

	t.link.Lock()
	t.conn = c
	t.link.Unlock()
	t.since.Store(time.Now().Unix())
	t.fire("connect")

	defer t.fire("disconnect")
	defer t.since.Store(0)

	t.mu.Lock()
	t.frame = c.Frame
	t.mu.Unlock()

	t.show()

	fitted := false

	for {
		ev, err := c.Receive()
		if err != nil {
			t.link.Lock()
			t.conn = nil
			t.link.Unlock()

			if ctx.Err() == nil {
				t.say("The connection was lost: " + err.Error())
			}

			return displayDropped
		}

		switch ev := ev.(type) {
		case rfb.UpdateEvent:
			for _, r := range ev.Rects {
				t.mark(r)
			}

			t.present()

			if !fitted {
				fitted = true

				if size := t.size(); size[0] > 1 && size[1] > 1 {
					c.SetSize(size[0], size[1])
				}
			}
		case rfb.ResizeEvent:
			t.mark(image.Rect(0, 0, ev.Width, ev.Height))
			t.onCanvas(func() { iup.Update(t.canvas) })
		case rfb.CursorEvent:
			rgba := make([]byte, len(ev.Pix))
			for i := 0; i+3 < len(rgba); i += 4 {
				rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = ev.Pix[i+2], ev.Pix[i+1], ev.Pix[i], ev.Pix[i+3]
			}

			t.pointer(false, ev.Width, ev.Height, ev.HotX, ev.HotY, rgba)
		case rfb.ClipboardEvent:
			t.copyOut(ev.Text)
		}
	}
}
