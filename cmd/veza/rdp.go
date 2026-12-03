package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/rdp"
	"github.com/gen2brain/rdp/bitmap"

	"github.com/gen2brain/veza/internal/pins"
	"github.com/gen2brain/veza/internal/store"
)

const (
	rdpFrameWait  = 200 * time.Millisecond
	rdpResizeWait = 400
	rdpMinWidth   = 200
	rdpMinHeight  = 200
)

type rdpTab struct {
	*session

	canvas iup.Ihandle
	cancel context.CancelFunc

	mu        sync.Mutex
	pixels    []byte
	width     int
	height    int
	dirty     image.Rectangle
	scheduled bool
	message   string

	client  *rdp.Client
	cursors map[[sha256.Size]byte]iup.Ihandle
	copied  string
	offered string
}

type scancode struct {
	code     byte
	extended bool
}

var rdpKeys = map[int]scancode{
	iup.K_ESC: {0x01, false}, iup.K_BS: {0x0E, false}, iup.K_TAB: {0x0F, false}, iup.K_CR: {0x1C, false}, iup.K_SP: {0x39, false},
	iup.K_LCTRL: {0x1D, false}, iup.K_RCTRL: {0x1D, true}, iup.K_LSHIFT: {0x2A, false}, iup.K_RSHIFT: {0x36, false},
	iup.K_LALT: {0x38, false}, iup.K_RALT: {0x38, true}, iup.K_CAPS: {0x3A, false}, iup.K_NUM: {0x45, false}, iup.K_SCROLL: {0x46, false},
	iup.K_INS: {0x52, true}, iup.K_DEL: {0x53, true}, iup.K_HOME: {0x47, true}, iup.K_END: {0x4F, true},
	iup.K_PGUP: {0x49, true}, iup.K_PGDN: {0x51, true}, iup.K_UP: {0x48, true}, iup.K_DOWN: {0x50, true},
	iup.K_LEFT: {0x4B, true}, iup.K_RIGHT: {0x4D, true}, iup.K_Menu: {0x5D, true}, iup.K_Print: {0x37, true},
	iup.K_F11: {0x57, false}, iup.K_F12: {0x58, false},
}

func init() {
	rows := []struct {
		first byte
		plain string
		shift string
	}{
		{0x02, "1234567890-=", "!@#$%^&*()_+"},
		{0x10, "qwertyuiop[]", "QWERTYUIOP{}"},
		{0x1E, "asdfghjkl;'`", "ASDFGHJKL:\"~"},
		{0x2B, "\\zxcvbnm,./", "|ZXCVBNM<>?"},
	}

	for _, row := range rows {
		for i := range len(row.plain) {
			rdpKeys[int(row.plain[i])] = scancode{row.first + byte(i), false}
			rdpKeys[int(row.shift[i])] = scancode{row.first + byte(i), false}
		}
	}

	for i := range 10 {
		rdpKeys[iup.K_F1+i] = scancode{0x3B + byte(i), false}
	}
}

func rdpPassword(n *store.Node, target string) (string, error) {
	if n.Resolve().Password == store.KeePass {
		return keepassPassword(n, askFromSession)
	}

	if owner := n.PasswordOwner(); owner != nil {
		if value, err := savedPassword(owner.ID); err == nil {
			return value, nil
		}
	}

	b, err := askSecret("Password", "Password for "+target)

	return string(b), err
}

var errHostRejected = errors.New("The certificate of the host was not accepted.")

func spaced(fingerprint string) string {
	var out strings.Builder

	for i := 0; i < len(fingerprint); i += 4 {
		if i > 0 && i%32 == 0 {
			out.WriteString("\n")
		} else if i > 0 {
			out.WriteString(" ")
		}

		out.WriteString(fingerprint[i:min(i+4, len(fingerprint))])
	}

	return out.String()
}

func trustHost(file, address, fingerprint string) error {
	hosts, err := pins.Open(file)
	if err != nil {
		return err
	}

	before, ok := hosts.Get(address)
	if ok && before == fingerprint {
		return nil
	}

	text := fmt.Sprintf("The host %s is not known.\n\nCertificate fingerprint (SHA-256):\n%s\n\nAccept the certificate and remember it?",
		address, spaced(fingerprint))
	if ok {
		text = fmt.Sprintf("The certificate of %s HAS CHANGED.\n\nSomeone may be intercepting the connection, or the host was reinstalled.\n\n"+
			"Remembered:\n%s\n\nPresented now:\n%s\n\nAccept the new certificate?", address, spaced(before), spaced(fingerprint))
	}

	title := "Unknown host"
	if ok {
		title = "Certificate changed"
	}

	if !askMain(func() bool { return iup.Alarm(title, text, "Cancel", "Accept", "") == 2 }) {
		return errHostRejected
	}

	return hosts.Set(address, fingerprint)
}

func openRDP(n *store.Node) {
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

	domain, userName := "", loginUser(n)
	if d, u, ok := strings.Cut(userName, "\\"); ok {
		domain, userName = d, u
	}

	address := net.JoinHostPort(resolved.Host, strconv.Itoa(resolved.Port))

	canvas := iup.Canvas().SetAttributes("EXPAND=YES, BORDER=NO, CANFOCUS=YES")
	ctx, cancel := context.WithCancel(context.Background())

	t := &rdpTab{session: &session{title: n.Name, view: canvas}, canvas: canvas, cancel: cancel, message: "Connecting to " + address + "..."}
	t.close = t.stop
	t.actions = []action{{"Send Ctrl+Alt+Del", func() {
		t.input(func(c *rdp.Client) {
			c.KeyScancode(0x1D, true, false)
			c.KeyScancode(0x38, true, false)
			c.KeyScancode(0x53, true, true)
			c.KeyScancode(0x53, false, true)
			c.KeyScancode(0x38, false, false)
			c.KeyScancode(0x1D, false, false)
		})
	}}}

	canvas.SetCallback("ACTION", iup.ActionFunc(t.draw))
	canvas.SetCallback("MOTION_CB", iup.MotionFunc(func(_ iup.Ihandle, x, y int, _ string) int {
		t.input(func(c *rdp.Client) { c.MouseMove(uint16(max(x, 0)), uint16(max(y, 0))) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("BUTTON_CB", iup.ButtonFunc(func(_ iup.Ihandle, button, pressed, x, y int, _ string) int {
		which := rdp.ButtonLeft

		switch button {
		case iup.BUTTON2:
			which = rdp.ButtonMiddle
		case iup.BUTTON3:
			which = rdp.ButtonRight
		}

		if pressed == 1 {
			iup.SetFocus(canvas)
		}

		t.input(func(c *rdp.Client) { c.MouseButton(which, pressed == 1, uint16(max(x, 0)), uint16(max(y, 0))) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("WHEEL_CB", iup.WheelFunc(func(_ iup.Ihandle, delta float64, x, y int, _ string) int {
		t.input(func(c *rdp.Client) { c.MouseWheel(uint16(max(x, 0)), uint16(max(y, 0)), int16(delta*120)) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("KEYPRESS_CB", iup.KeyPressFunc(func(_ iup.Ihandle, key, press int) int {
		if sc, ok := rdpKeys[iup.XKeyBase(key)]; ok {
			t.input(func(c *rdp.Client) { c.KeyScancode(sc.code, press == 1, sc.extended) })
		}

		return iup.IGNORE
	}))

	resize := iup.Timer().SetAttribute("TIME", rdpResizeWait)
	resize.SetCallback("ACTION_CB", iup.TimerActionFunc(func(iup.Ihandle) int {
		resize.SetAttribute("RUN", "NO")

		w, h := t.wanted()
		t.input(func(c *rdp.Client) {
			if cw, ch := c.DesktopSize(); cw != w || ch != h {
				c.Resize(uint16(w), uint16(h))
			}
		})

		return iup.DEFAULT
	}))
	canvas.SetCallback("RESIZE_CB", iup.ResizeFunc(func(iup.Ihandle, int, int) int {
		resize.SetAttribute("RUN", "NO")
		resize.SetAttribute("RUN", "YES")

		return iup.DEFAULT
	}))
	canvas.SetCallback("GETFOCUS_CB", iup.GetFocusFunc(func(iup.Ihandle) int {
		t.offer()

		return iup.DEFAULT
	}))
	canvas.SetCallback("DESTROY_CB", iup.DestroyFunc(func(iup.Ihandle) int {
		iup.Destroy(resize)

		for _, image := range t.cursors {
			iup.Destroy(image)
		}

		return iup.DEFAULT
	}))

	addSession(t.session)

	go t.run(ctx, n, hops, filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "rdp_hosts.json"), address, domain, userName)
}

func (t *rdpTab) wanted() (int, int) {
	_, w, h := iup.GetInt2(t.canvas, "DRAWSIZE")

	return max(w, rdpMinWidth) &^ 1, max(h, rdpMinHeight)
}

func (t *rdpTab) input(f func(c *rdp.Client)) {
	t.mu.Lock()
	c := t.client
	t.mu.Unlock()

	if c != nil {
		f(c)
	}
}

func (t *rdpTab) say(text string) {
	t.mu.Lock()
	t.message = text
	t.mu.Unlock()

	onMain(func() { iup.Update(t.canvas) })
}

func (t *rdpTab) run(ctx context.Context, n *store.Node, hops []*store.Node, known, address, domain, userName string) {
	size := askMain(func() [2]int {
		w, h := t.wanted()

		return [2]int{w, h}
	})

	options := []rdp.Option{
		rdp.WithDesktopSize(uint16(size[0]), uint16(size[1])),
		rdp.WithServerCertCheck(func(fingerprint string) error { return trustHost(known, address, fingerprint) }),
		rdp.WithPasswordPrompt(func() (string, error) { return rdpPassword(n, userName+"@"+address) }),
	}

	if len(hops) > 0 {
		clients, err := dialHops(ctx, hops, func(text string) { t.say(strings.TrimSpace(text)) })
		if err != nil {
			t.say(err.Error())

			return
		}

		defer closeClients(clients)

		options = append(options, rdp.WithDialer(clients[len(clients)-1].Dial))
		t.say("Connecting to " + address + " through " + hops[len(hops)-1].Name + "...")
	}

	c := rdp.NewClient(address, domain, userName, "", options...)
	c.OnBitmap = func(rects []bitmap.Rect) { t.paint(c, rects) }
	c.OnPointer = t.pointer
	c.OnClipboard = func(text string) {
		onMain(func() {
			t.copied = text

			clipboard := iup.Clipboard()
			clipboard.SetAttribute("TEXT", text)
			iup.Destroy(clipboard)
		})
	}

	if err := c.Connect(); err != nil {
		t.say(err.Error())

		return
	}

	t.mu.Lock()
	t.client = c
	t.message = ""
	t.mu.Unlock()

	go func() {
		<-ctx.Done()
		c.Close()
	}()

	for ctx.Err() == nil {
		if _, err := c.PumpFrame(rdpFrameWait); err != nil {
			t.mu.Lock()
			t.client = nil
			t.mu.Unlock()

			if ctx.Err() == nil {
				t.say("The session has ended: " + err.Error())
			}

			return
		}

		t.present()
	}
}

func (t *rdpTab) paint(c *rdp.Client, rects []bitmap.Rect) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if w, h := c.DesktopSize(); w != t.width || h != t.height || t.pixels == nil {
		t.width, t.height = w, h
		t.pixels = make([]byte, w*h*4)
		t.dirty = image.Rect(0, 0, w, h)
	}

	for i := range rects {
		r := &rects[i]
		area := image.Rect(r.DestLeft, r.DestTop, r.DestLeft+r.Width, r.DestTop+r.Height).Intersect(image.Rect(0, 0, t.width, t.height))

		for y := area.Min.Y; y < area.Max.Y; y++ {
			src := r.RGBA[((y-r.DestTop)*r.Width+area.Min.X-r.DestLeft)*4:]
			dst := t.pixels[(y*t.width+area.Min.X)*4 : (y*t.width+area.Max.X)*4]

			for x := 0; x < len(dst); x += 4 {
				dst[x], dst[x+1], dst[x+2] = src[x+2], src[x+1], src[x]
			}
		}

		t.dirty = t.dirty.Union(area)
	}
}

func (t *rdpTab) present() {
	t.mu.Lock()
	dirty := t.dirty
	t.dirty = image.Rectangle{}
	schedule := !dirty.Empty() && !t.scheduled
	t.scheduled = t.scheduled || schedule
	t.mu.Unlock()

	if !schedule {
		if !dirty.Empty() {
			t.mu.Lock()
			t.dirty = t.dirty.Union(dirty)
			t.mu.Unlock()
		}

		return
	}

	onMain(func() {
		t.mu.Lock()
		t.scheduled = false
		rest := t.dirty
		t.dirty = image.Rectangle{}
		t.mu.Unlock()

		area := dirty.Union(rest)
		t.canvas.SetAttribute("UPDATERECT", fmt.Sprintf("%d %d %d %d", area.Min.X, area.Min.Y, area.Max.X, area.Max.Y))
	})
}

func (t *rdpTab) draw(ih iup.Ihandle) int {
	iup.DrawBegin(ih)
	defer iup.DrawEnd(ih)

	w, h := iup.DrawGetSize(ih)

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.pixels == nil || t.message != "" {
		ih.SetAttribute("DRAWCOLOR", "0 0 0")
		ih.SetAttribute("DRAWSTYLE", "FILL")
		iup.DrawRectangle(ih, 0, 0, w-1, h-1)
		ih.SetAttribute("DRAWCOLOR", "200 200 200")
		iup.DrawText(ih, t.message, 16, 16, -1, -1)

		return iup.DEFAULT
	}

	clip := image.Rect(0, 0, w, h)

	var x1, y1, x2, y2 int
	if _, err := fmt.Sscanf(ih.GetAttribute("CLIPRECT"), "%d %d %d %d", &x1, &y1, &x2, &y2); err == nil {
		clip = image.Rect(x1, y1, x2+1, y2+1)
	}

	if w > t.width || h > t.height {
		ih.SetAttribute("DRAWCOLOR", "0 0 0")
		ih.SetAttribute("DRAWSTYLE", "FILL")

		if w > t.width {
			iup.DrawRectangle(ih, t.width, 0, w-1, h-1)
		}

		if h > t.height {
			iup.DrawRectangle(ih, 0, t.height, w-1, h-1)
		}
	}

	src := clip.Intersect(image.Rect(0, 0, t.width, t.height))
	if src.Empty() {
		return iup.DEFAULT
	}

	ih.SetAttribute("DRAWIMAGESRCRECT", fmt.Sprintf("%d %d %d %d", src.Min.X, src.Min.Y, src.Max.X-1, src.Max.Y-1))
	iup.DrawBitmap(ih, t.pixels, t.width, t.height, t.width*4, src.Min.X, src.Min.Y, src.Dx(), src.Dy())
	ih.SetAttribute("DRAWIMAGESRCRECT", nil)

	return iup.DEFAULT
}

func (t *rdpTab) pointer(p *rdp.Pointer) {
	if p.Hidden || p.Default || p.Width <= 0 || p.Height <= 0 || len(p.RGBA) != p.Width*p.Height*4 {
		name := "ARROW"
		if p.Hidden {
			name = "NONE"
		}

		onMain(func() { t.canvas.SetAttribute("CURSOR", name) })

		return
	}

	pixels := bytes.Clone(p.RGBA)
	key := sha256.Sum256(fmt.Appendf(pixels, "%d %d %d %d", p.Width, p.Height, p.HotX, p.HotY))
	width, height, hotX, hotY := p.Width, p.Height, p.HotX, p.HotY

	onMain(func() {
		shape, ok := t.cursors[key]
		if !ok {
			shape = iup.ImageRGBA(width, height, pixels)
			shape.SetAttribute("HOTSPOT", fmt.Sprintf("%d:%d", hotX, hotY))

			if t.cursors == nil {
				t.cursors = map[[sha256.Size]byte]iup.Ihandle{}
			}

			t.cursors[key] = shape
		}

		iup.SetAttributeHandle(t.canvas, "CURSOR", shape)
	})
}

func (t *rdpTab) offer() {
	clipboard := iup.Clipboard()
	text := iup.GetAttribute(clipboard, "TEXT")
	iup.Destroy(clipboard)

	if text == "" || text == t.offered || text == t.copied {
		return
	}

	t.offered = text
	t.input(func(c *rdp.Client) {
		if c.ClipboardReady() {
			c.SetClipboard(text)
		}
	})
}

func (t *rdpTab) stop() {
	t.cancel()
}
