package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"net"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/rdp"
	"github.com/gen2brain/rdp/bitmap"
	"github.com/gen2brain/rdp/mcs"

	"github.com/gen2brain/veza/internal/pins"
	"github.com/gen2brain/veza/internal/store"
)

const rdpFrameWait = 200 * time.Millisecond

type rdpTab struct {
	*display

	cancel context.CancelFunc

	client *rdp.Client
	h264   h264Counts
	queued []func(c *rdp.Client)
	shot   rdpFacts
}

type rdpFacts struct {
	width, height int
	pipeline      bool
	missing       string
	cert          string
}

func (t *rdpTab) later(f func(c *rdp.Client)) {
	t.mu.Lock()
	if t.client != nil {
		t.queued = append(t.queued, f)
	}
	t.mu.Unlock()
}

func (t *rdpTab) runQueued(c *rdp.Client) {
	t.mu.Lock()
	queued := t.queued
	t.queued = nil
	t.mu.Unlock()

	for _, f := range queued {
		f(c)
	}
}

func (t *rdpTab) snapshot(c *rdp.Client) {
	w, h := c.DesktopSize()
	shot := rdpFacts{width: w, height: h, pipeline: c.GFXActive(), cert: spaced(c.ServerCertFingerprint())}

	if missing := c.GFXUnsupported(); len(missing) > 0 {
		shot.missing = fmt.Sprint(missing)
	}

	t.mu.Lock()
	t.shot = shot
	t.mu.Unlock()
}

func (t *rdpTab) facts() (rdpFacts, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.shot, t.client != nil
}

func (t *rdpTab) graphics(f rdpFacts) string {
	switch frames, hardware := t.h264.frames.Load(), t.h264.hardware.Load(); {
	case !f.pipeline:
		return "bitmaps"
	case frames == 0:
		return "pipeline"
	case hardware > 0:
		return "H.264 in hardware"
	}

	return "H.264"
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
	iup.K_F11: {0x57, false}, iup.K_F12: {0x58, false}, iup.K_LSUPER: {0x5B, true}, iup.K_RSUPER: {0x5C, true},

	iup.K_KP_7: {0x47, false}, iup.K_KP_8: {0x48, false}, iup.K_KP_9: {0x49, false}, iup.K_KP_MINUS: {0x4A, false},
	iup.K_KP_4: {0x4B, false}, iup.K_KP_5: {0x4C, false}, iup.K_KP_6: {0x4D, false}, iup.K_KP_PLUS: {0x4E, false},
	iup.K_KP_1: {0x4F, false}, iup.K_KP_2: {0x50, false}, iup.K_KP_3: {0x51, false},
	iup.K_KP_0: {0x52, false}, iup.K_KP_DECIMAL: {0x53, false}, iup.K_KP_MULT: {0x37, false},
	iup.K_KP_DIV: {0x35, true}, iup.K_KP_CR: {0x1C, true},
	iup.K_KP_HOME: {0x47, false}, iup.K_KP_UP: {0x48, false}, iup.K_KP_PGUP: {0x49, false},
	iup.K_KP_LEFT: {0x4B, false}, iup.K_KP_MIDDLE: {0x4C, false}, iup.K_KP_RIGHT: {0x4D, false},
	iup.K_KP_END: {0x4F, false}, iup.K_KP_DOWN: {0x50, false}, iup.K_KP_PGDN: {0x51, false},
	iup.K_KP_INS: {0x52, false}, iup.K_KP_DEL: {0x53, false},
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

const pauseScan = 0xE046

type keyEvent struct {
	scancode
	down  bool
	pause bool
}

func physical(scan int) (scancode, bool) {
	if scan <= 0 || scan&^0xE0FF != 0 || scan&0xFF00 != 0 && scan&0xFF00 != 0xE000 {
		return scancode{}, false
	}

	return scancode{byte(scan), scan&0xE000 != 0}, true
}

func rdpKeyEvents(key, press int, cmdIsCtrl bool, scan int) []keyEvent {
	if (scan == pauseScan || scan == 0 && iup.XKeyBase(key) == iup.K_PAUSE) && !iup.IsCtrlXKey(key) {
		if press != 1 {
			return nil
		}

		return []keyEvent{{pause: true}}
	}

	sc, ok := physical(scan)
	if !ok {
		sc, ok = rdpKeys[iup.XKeyBase(key)]
	}

	if !ok {
		return nil
	}

	if cmdIsCtrl && iup.IsSysXKey(key) {
		if press != 1 {
			return nil
		}

		ctrl := rdpKeys[iup.K_LCTRL]

		return []keyEvent{{scancode: ctrl, down: true}, {scancode: sc, down: true}, {scancode: sc}, {scancode: ctrl}}
	}

	return []keyEvent{{scancode: sc, down: press == 1}}
}

func nodePassword(n *store.Node, target string, k *keeper) (string, error) {
	if n.Resolve().Password == store.KeePass {
		return keepassPassword(n, askFromSession)
	}

	if owner := n.PasswordOwner(); owner != nil {
		if value, err := savedPassword(owner.ID); err == nil {
			return value, nil
		}
	}

	return k.ask(n, target)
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

	domain, userName := resolved.Domain, loginUser(n)
	if d, u, ok := strings.Cut(userName, "\\"); ok {
		domain, userName = d, u
	}

	address := net.JoinHostPort(resolved.Host, strconv.Itoa(resolved.Port))

	ctx, cancel := context.WithCancel(context.Background())

	t := &rdpTab{display: newDisplay(n.Name, "Connecting to "+address+"..."), cancel: cancel}
	canvas := t.canvas
	t.close = t.stop
	t.icon = "window"
	t.node = n
	t.lookup = variables(n, resolved.Host, resolved.Port, userName, false)

	if auto, err := automate(n, resolved.Host, resolved.Port, userName); err == nil {
		t.auto = auto
	} else {
		say(err.Error())
	}
	t.compose()
	t.summary = func() string {
		f, ok := t.facts()
		if !ok {
			return ""
		}

		return fmt.Sprintf("%d×%d, %s", f.width, f.height, t.graphics(f))
	}
	t.session.facts = func() [][2]string {
		var rows [][2]string

		if f, ok := t.facts(); ok {
			rows = append(rows, [2]string{"Desktop", fmt.Sprintf("%d x %d", f.width, f.height)}, [2]string{"Certificate", f.cert})

			switch frames := t.h264.frames.Load(); {
			case f.pipeline && frames > 0:
				rows = append(rows, [2]string{"Graphics", fmt.Sprintf("pipeline, %d H.264 frames, %d in hardware", frames, t.h264.hardware.Load())})
			case f.pipeline:
				rows = append(rows, [2]string{"Graphics", "pipeline"})
			default:
				rows = append(rows, [2]string{"Graphics", "bitmaps"})
			}

			if f.missing != "" {
				rows = append(rows, [2]string{"Not decoded", f.missing})
			}
		}

		if len(hops) > 0 {
			rows = append(rows, [2]string{"Through", hops[len(hops)-1].Name})
		}

		return rows
	}
	t.locked.Store(resolved.ViewOnly == store.On)
	t.actions = append(t.shots(), action{"View only on or off", func() { t.locked.Store(!t.locked.Load()) }}, action{"Send Ctrl+Alt+Del", func() {
		t.control(func(c *rdp.Client) {
			c.KeyScancode(0x1D, true, false)
			c.KeyScancode(0x38, true, false)
			c.KeyScancode(0x53, true, true)
			c.KeyScancode(0x53, false, true)
			c.KeyScancode(0x38, false, false)
			c.KeyScancode(0x1D, false, false)
		})
	}})

	canvas.SetCallback("MOTION_CB", iup.MotionFunc(func(_ iup.Ihandle, x, y int, _ string) int {
		x, y = t.remote(x, y)
		t.control(func(c *rdp.Client) { c.MouseMove(uint16(max(x, 0)), uint16(max(y, 0))) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("BUTTON_CB", iup.ButtonFunc(func(_ iup.Ihandle, button, pressed, x, y int, _ string) int {
		if pressed == 1 {
			t.again()
		}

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

		x, y = t.remote(x, y)

		t.control(func(c *rdp.Client) { c.MouseButton(which, pressed == 1, uint16(max(x, 0)), uint16(max(y, 0))) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("WHEEL_CB", iup.WheelFunc(func(_ iup.Ihandle, delta float64, x, y int, _ string) int {
		x, y = t.remote(x, y)
		t.control(func(c *rdp.Client) { c.MouseWheel(uint16(max(x, 0)), uint16(max(y, 0)), int16(delta*120)) })

		return iup.DEFAULT
	}))
	canvas.SetCallback("KEYPRESS_CB", iup.KeyPressFunc(func(_ iup.Ihandle, key, press int) int {
		if press == 1 && iup.XKeyBase(key) == iup.K_CR {
			t.again()
		}

		if leaveKey(key, press) {
			t.control(func(c *rdp.Client) {
				for _, k := range []int{iup.K_LCTRL, iup.K_RCTRL, iup.K_LALT, iup.K_RALT} {
					c.KeyScancode(rdpKeys[k].code, false, rdpKeys[k].extended)
				}
			})
			leave()

			return iup.IGNORE
		}

		scan, _ := strconv.Atoi(iup.GetGlobal("KEYSCANCODE"))

		if events := rdpKeyEvents(key, press, runtime.GOOS == "darwin", scan); len(events) > 0 {
			t.control(func(c *rdp.Client) {
				for _, e := range events {
					if e.pause {
						c.Pause()
					} else {
						c.KeyScancode(e.code, e.down, e.extended)
					}
				}
			})
		}

		return iup.IGNORE
	}))

	known := filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "rdp_hosts.json")

	reconnect := resolved.Reconnect == store.On

	t.onResize(func() {
		go t.loop(ctx, reconnect, func() int { return t.run(ctx, n, hops, known, address, domain, userName) })
	}, func(w, h int) {
		t.later(func(c *rdp.Client) {
			if cw, ch := c.DesktopSize(); cw != w || ch != h {
				c.Resize(uint16(w), uint16(h))
			}
		})
	})
	t.session.offer = t.offer
	grabbing(t.session, canvas, func() {
		t.offer()
		t.syncLocks()
	})
	addSession(t.session)
}

func lockState() (caps, num, scroll, ok bool) {
	state := iup.GetGlobal("LOCKKEYSTATE")
	if runtime.GOOS == "darwin" || len(state) != 3 {
		return false, false, false, false
	}

	return state[0] == 'C', state[1] == 'N', state[2] == 'S', true
}

func (t *rdpTab) syncLocks() {
	if caps, num, scroll, ok := lockState(); ok {
		t.control(func(c *rdp.Client) { c.SyncLocks(caps, num, scroll) })
	}
}

func (t *rdpTab) control(f func(c *rdp.Client)) {
	if !t.locked.Load() {
		t.input(f)
	}
}

func (t *rdpTab) input(f func(c *rdp.Client)) {
	t.mu.Lock()
	c := t.client
	t.mu.Unlock()

	if c != nil {
		f(c)
	}
}

func (t *rdpTab) run(ctx context.Context, n *store.Node, hops []*store.Node, known, address, domain, userName string) int {
	size := t.size()
	if size[0] == 0 {
		return displayFailed
	}

	options := []rdp.Option{
		rdp.WithDesktopSize(uint16(size[0]), uint16(size[1])),
		rdp.WithServerCertCheck(func(fingerprint string) error { return trustHost(known, address, fingerprint) }),
		rdp.WithPasswordPrompt(func() (string, error) {
			return t.password(func() (string, error) { return nodePassword(n, userName+"@"+address, &t.keep) })
		}),
	}

	if len(hops) > 0 {
		clients, err := dialHops(ctx, hops, func(text string) { t.say(strings.TrimSpace(text)) }, nil)
		if err != nil {
			t.say(err.Error())

			return displayFailed
		}

		defer closeClients(clients)

		options = append(options, rdp.WithDialer(clients[len(clients)-1].Dial))
		t.say("Connecting to " + address + " through " + hops[len(hops)-1].Name + "...")
	}

	comp := rdp.NewCompositor()
	comp.OnFrame = func(dirty image.Rectangle) { t.drawFrame(comp, dirty) }
	options = append(options, rdp.WithGFX(comp, rdp.GFXOptions{H264: newH264(&t.h264)}))

	c := rdp.NewClient(address, domain, userName, "", options...)
	c.OnBitmap = func(rects []bitmap.Rect) { t.paint(c, rects) }
	c.OnPointer = func(p *rdp.Pointer) {
		t.pointer(p.Hidden, p.Width, p.Height, p.HotX, p.HotY, bytes.Clone(p.RGBA))
	}
	c.OnClipboard = t.copyOut
	c.OnLogon = t.keep.proven

	if n.Resolve().Sound != store.Off {
		sound := newPlayer(func(err error) {
			onMain(func() { say(t.title + ": no sound: " + err.Error()) })
		})
		defer sound.close()

		c.OnAudio = sound.play
	}

	if err := c.Connect(); err != nil {
		if errors.Is(err, context.Canceled) {
			t.say("Canceled.")

			return displayFailed
		}

		if !unreachable(err) {
			t.prove(false)
		}

		t.say(err.Error())

		return displayFailed
	}

	t.prove(true)
	onMain(t.syncLocks)

	if c.NLA() {
		t.keep.proven()
	}

	defer func() {
		if t.keep.unconfirmed() {
			onMain(func() { say(t.title + ": the server did not confirm the login, so the password was not kept") })
		}
	}()

	typeText := func(text string) error {
		return lines(text, c.KeyUnicode, func() error { return c.PressKey(rdpKeys[iup.K_CR].code, false) })
	}

	t.mu.Lock()
	t.typeText = typeText
	t.mu.Unlock()

	t.snapshot(c)

	t.mu.Lock()
	t.client = c
	t.mu.Unlock()
	t.since.Store(time.Now().Unix())
	t.fire("connect")

	defer t.fire("disconnect")
	defer t.since.Store(0)

	t.show()

	done := make(chan struct{})
	defer close(done)

	go func() {
		select {
		case <-ctx.Done():
		case <-done:
		}

		c.Close()
	}()

	shot := time.Now()

	for ctx.Err() == nil {
		if _, err := c.PumpFrame(rdpFrameWait); err != nil {
			t.mu.Lock()
			t.client, t.queued = nil, nil
			t.mu.Unlock()

			if errors.Is(err, mcs.ErrDisconnected) {
				t.say("The session has ended.")

				return displayEnded
			}

			t.say("The connection was lost: " + err.Error())

			return displayDropped
		}

		t.present()
		t.runQueued(c)

		if time.Since(shot) >= time.Second {
			t.snapshot(c)
			shot = time.Now()
		}
	}

	return displayEnded
}

func (t *rdpTab) drawFrame(comp *rdp.Compositor, dirty image.Rectangle) {
	pix, w, h := comp.Picture()

	t.mu.Lock()
	defer t.mu.Unlock()

	if w != t.width || h != t.height || t.pixels == nil {
		t.width, t.height = w, h
		t.pixels = make([]byte, w*h*4)
		dirty = image.Rect(0, 0, w, h)
	}

	dirty = dirty.Intersect(image.Rect(0, 0, w, h))

	for y := dirty.Min.Y; y < dirty.Max.Y; y++ {
		src := pix[(y*w+dirty.Min.X)*4 : (y*w+dirty.Max.X)*4]
		dst := t.pixels[(y*w+dirty.Min.X)*4 : (y*w+dirty.Max.X)*4]

		for x := 0; x < len(dst); x += 4 {
			dst[x], dst[x+1], dst[x+2] = src[x+2], src[x+1], src[x]
		}
	}

	t.dirty = t.dirty.Union(dirty)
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

func (t *rdpTab) offer() {
	if text, ok := t.copyIn(); ok {
		t.later(func(c *rdp.Client) {
			if c.ClipboardReady() {
				c.SetClipboard(text)
			}
		})
	}
}

func (t *rdpTab) stop() {
	t.cancel()
}
