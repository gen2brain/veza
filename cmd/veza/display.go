package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/pngn"

	"github.com/gen2brain/veza/internal/proc"
	"github.com/gen2brain/veza/internal/script"
)

const (
	displayResizeWait = 400
	displayMinWidth   = 200
	displayMinHeight  = 200
)

type display struct {
	*session

	canvas iup.Ihandle

	mu        sync.Mutex
	pixels    []byte
	width     int
	height    int
	dirty     image.Rectangle
	scheduled bool
	message   string

	frame   func(f func(pix []byte, width, height int))
	locked  atomic.Bool
	copied  string
	offered string
	cursors map[[sha256.Size]byte]iup.Ihandle

	wake chan struct{}
	idle atomic.Bool

	secret string
	proven bool

	auto automation

	typeText func(text string) error
}

func (d *display) password(ask func() (string, error)) (string, error) {
	d.mu.Lock()
	secret, proven := d.secret, d.proven
	d.mu.Unlock()

	if proven {
		return secret, nil
	}

	secret, err := ask()
	if err == nil {
		d.mu.Lock()
		d.secret = secret
		d.mu.Unlock()
	}

	return secret, err
}

func (d *display) prove(ok bool) {
	d.mu.Lock()
	d.proven = ok

	if !ok {
		d.secret = ""
	}

	d.mu.Unlock()
}

const (
	displayFailed = iota
	displayEnded
	displayDropped
)

func (d *display) again() {
	if d.idle.Load() {
		select {
		case d.wake <- struct{}{}:
		default:
		}
	}
}

func (d *display) loop(ctx context.Context, reconnect bool, once func() int) {
	delay := retryFirst
	retrying := false

	for {
		began := time.Now()

		d.setPhase("connecting")

		outcome := d.attempt(ctx, once)

		if ctx.Err() != nil {
			return
		}

		d.mu.Lock()
		last := d.message
		d.mu.Unlock()

		if time.Since(began) > retryLimit {
			delay = retryFirst
		}

		var timer <-chan time.Time

		retrying = reconnect && (outcome == displayDropped || retrying && outcome == displayFailed)

		switch outcome {
		case displayFailed:
			d.setPhase("failed")
		case displayDropped:
			d.setPhase("connection lost")
		default:
			d.setPhase("ended")
		}

		if retrying {
			d.say(fmt.Sprintf("%s\nConnecting again in %d seconds; press Enter or click to do it now.", last, int(delay.Seconds())))
			d.retryAfter(delay)
			timer = time.After(delay)
			delay = min(2*delay, retryLimit)
		} else {
			d.say(last + "\nPress Enter or click to connect again.")
		}

		if outcome != displayFailed {
			d.tell(strings.SplitN(last, "\n", 2)[0])
		}

		select {
		case <-d.wake:
		default:
		}

		d.idle.Store(true)

		select {
		case <-d.wake:
		case <-timer:
		case <-ctx.Done():
			return
		}

		d.idle.Store(false)
		d.say("Connecting again...")
	}
}

func (d *display) scriptSession(context.Context) *script.Session {
	return &script.Session{
		Name: d.title, Kind: "desktop",
		Write: func(data []byte) error {
			d.mu.Lock()
			typeText := d.typeText
			d.mu.Unlock()

			if d.since.Load() == 0 || typeText == nil {
				return errors.New("the session is not connected")
			}

			if d.locked.Load() {
				return errors.New("the session is view only")
			}

			return typeText(string(data))
		},
		Log:       func(text string) { onMain(func() { say(d.title + ": " + text) }) },
		Close:     func() { onMain(func() { closeSession(d.session) }) },
		Reconnect: d.again,
	}
}

func (d *display) fire(event string) {
	if e := engine.Load(); e != nil && e.Has(event) {
		e.Fire(event, d.scriptSession(context.Background()), nil)
	}
}

func lines(text string, key func(r rune) error, enter func() error) error {
	previous := rune(0)

	for _, r := range text {
		var err error

		switch {
		case r == '\n' && previous == '\r':
		case r == '\r' || r == '\n':
			err = enter()
		default:
			err = key(r)
		}

		if err != nil {
			return err
		}

		previous = r
	}

	return nil
}

func (d *display) attempt(ctx context.Context, once func() int) int {
	if d.auto.before != "" {
		d.say("Before: " + d.auto.shown[0])
	}

	stop, err := d.auto.runBefore(ctx, &output{})
	if err != nil {
		d.say(err.Error())

		return displayFailed
	}

	outcome := once()
	stop()

	if outcome != displayFailed && strings.TrimSpace(d.auto.after) != "" {
		out := &output{}
		cmd := proc.Shell(context.WithoutCancel(ctx), d.auto.after)
		cmd.Stdout, cmd.Stderr = out, out

		if err := cmd.Run(); err != nil && ctx.Err() == nil {
			text := "After failed: " + err.Error()
			if line := out.last(); line != "" {
				text += ": " + line
			}

			onMain(func() { say(text) })
		}
	}

	return outcome
}

func (d *display) tell(body string) {
	onMain(func() {
		if settings.Notify && position(d.session) >= 0 && !watching(d.session) {
			notify(d.title, body, nil, func(action int) {
				if action >= 0 {
					reveal(d.session)
				}
			})
		}
	})
}

func newDisplay(title, message string) *display {
	canvas := iup.Canvas().SetAttributes("EXPAND=YES, BORDER=NO, CANFOCUS=YES")
	d := &display{session: &session{name: title, title: title, view: canvas, icon: "monitor"}, canvas: canvas, message: message, wake: make(chan struct{}, 1)}
	d.summary = func() string {
		d.mu.Lock()
		defer d.mu.Unlock()

		if d.width == 0 {
			return ""
		}

		return fmt.Sprintf("%d×%d", d.width, d.height)
	}
	d.scripted = d.scriptSession
	d.flags = func() []string {
		if d.locked.Load() {
			return []string{"view only"}
		}

		return nil
	}

	d.frame = func(f func(pix []byte, width, height int)) {
		d.mu.Lock()
		defer d.mu.Unlock()

		f(d.pixels, d.width, d.height)
	}

	canvas.SetCallback("ACTION", iup.ActionFunc(d.draw))
	canvas.SetCallback("DESTROY_CB", iup.DestroyFunc(func(iup.Ihandle) int {
		for _, shape := range d.cursors {
			iup.Destroy(shape)
		}

		return iup.DEFAULT
	}))

	return d
}

func (d *display) onResize(start func(), apply func(width, height int)) {
	started := false

	timer := iup.Timer().SetAttribute("TIME", displayResizeWait)
	timer.SetCallback("ACTION_CB", iup.TimerActionFunc(func(iup.Ihandle) int {
		timer.SetAttribute("RUN", "NO")
		apply(d.wanted())

		return iup.DEFAULT
	}))
	d.canvas.SetCallback("RESIZE_CB", iup.ResizeFunc(func(_ iup.Ihandle, width, height int) int {
		if !started {
			if width > 1 && height > 1 {
				started = true
				start()
			}

			return iup.DEFAULT
		}

		timer.SetAttribute("RUN", "NO")
		timer.SetAttribute("RUN", "YES")

		return iup.DEFAULT
	}))
	d.canvas.SetCallback("UNMAP_CB", iup.UnmapFunc(func(iup.Ihandle) int {
		iup.Destroy(timer)

		return iup.DEFAULT
	}))
}

func (d *display) onCanvas(f func()) {
	onMain(func() {
		if position(d.session) >= 0 {
			f()
		}
	})
}

func (d *display) size() [2]int {
	return askMain(func() [2]int {
		if position(d.session) < 0 {
			return [2]int{}
		}

		w, h := d.wanted()

		return [2]int{w, h}
	})
}

func (d *display) wanted() (int, int) {
	_, w, h := iup.GetInt2(d.canvas, "DRAWSIZE")

	return max(w, displayMinWidth) &^ 1, max(h, displayMinHeight)
}

func (d *display) say(text string) {
	d.mu.Lock()
	d.message = text
	d.mu.Unlock()

	d.onCanvas(func() { iup.Update(d.canvas) })
}

func (d *display) show() {
	d.say("")
}

func (d *display) mark(area image.Rectangle) {
	d.mu.Lock()
	d.dirty = d.dirty.Union(area)
	d.mu.Unlock()
}

func (d *display) present() {
	d.mu.Lock()
	schedule := !d.dirty.Empty() && !d.scheduled
	d.scheduled = d.scheduled || schedule
	d.mu.Unlock()

	if !schedule {
		return
	}

	d.onCanvas(func() {
		d.mu.Lock()
		d.scheduled = false
		area := d.dirty
		d.dirty = image.Rectangle{}
		d.mu.Unlock()

		v := d.view()
		x1, y1 := int(math.Floor(float64(area.Min.X)*v.scale))+v.x-1, int(math.Floor(float64(area.Min.Y)*v.scale))+v.y-1
		x2, y2 := int(math.Ceil(float64(area.Max.X)*v.scale))+v.x+1, int(math.Ceil(float64(area.Max.Y)*v.scale))+v.y+1

		d.canvas.SetAttribute("UPDATERECT", fmt.Sprintf("%d %d %d %d", max(x1, 0), max(y1, 0), x2, y2))
	})
}

type view struct {
	scale float64
	x, y  int
}

func fit(canvasW, canvasH, width, height int) view {
	if width <= 0 || height <= 0 || canvasW <= 0 || canvasH <= 0 {
		return view{scale: 1}
	}

	scale := min(1, float64(canvasW)/float64(width), float64(canvasH)/float64(height))

	return view{scale: scale, x: max(0, (canvasW-int(float64(width)*scale))/2), y: max(0, (canvasH-int(float64(height)*scale))/2)}
}

func (d *display) view() view {
	_, w, h := iup.GetInt2(d.canvas, "DRAWSIZE")

	d.mu.Lock()
	frame := d.frame
	d.mu.Unlock()

	var v view

	frame(func(_ []byte, width, height int) { v = fit(w, h, width, height) })

	return v
}

func (d *display) remote(x, y int) (int, int) {
	v := d.view()

	return max(0, int(float64(x-v.x)/v.scale)), max(0, int(float64(y-v.y)/v.scale))
}

func (d *display) draw(ih iup.Ihandle) int {
	iup.DrawBegin(ih)
	defer iup.DrawEnd(ih)

	w, h := iup.DrawGetSize(ih)

	d.mu.Lock()
	message := d.message
	frame := d.frame
	d.mu.Unlock()

	blank := func() {
		ih.SetAttribute("DRAWCOLOR", "0 0 0")
		ih.SetAttribute("DRAWSTYLE", "FILL")
		iup.DrawRectangle(ih, 0, 0, w-1, h-1)
	}

	if message != "" {
		blank()
		ih.SetAttribute("DRAWCOLOR", "200 200 200")
		iup.DrawText(ih, message, 16, 16, -1, -1)

		return iup.DEFAULT
	}

	clip := image.Rect(0, 0, w, h)

	var x1, y1, x2, y2 int
	if _, err := fmt.Sscanf(ih.GetAttribute("CLIPRECT"), "%d %d %d %d", &x1, &y1, &x2, &y2); err == nil {
		clip = image.Rect(x1, y1, x2+1, y2+1)
	}

	frame(func(pix []byte, width, height int) {
		if len(pix) == 0 {
			blank()

			return
		}

		v := fit(w, h, width, height)
		shown := image.Rect(v.x, v.y, v.x+int(float64(width)*v.scale), v.y+int(float64(height)*v.scale))

		if !clip.In(shown) {
			blank()
			clip = image.Rect(0, 0, w, h)
		}

		clip = clip.Intersect(shown)
		if clip.Empty() {
			return
		}

		bx1 := max(0, int(math.Floor(float64(clip.Min.X-v.x)/v.scale)))
		by1 := max(0, int(math.Floor(float64(clip.Min.Y-v.y)/v.scale)))
		bx2 := min(width, int(math.Ceil(float64(clip.Max.X-v.x)/v.scale)))
		by2 := min(height, int(math.Ceil(float64(clip.Max.Y-v.y)/v.scale)))

		if bx2 <= bx1 || by2 <= by1 {
			return
		}

		dx1, dy1 := v.x+int(math.Round(float64(bx1)*v.scale)), v.y+int(math.Round(float64(by1)*v.scale))
		dx2, dy2 := v.x+int(math.Round(float64(bx2)*v.scale)), v.y+int(math.Round(float64(by2)*v.scale))

		ih.SetAttribute("DRAWIMAGESRCRECT", fmt.Sprintf("%d %d %d %d", bx1, by1, bx2-1, by2-1))
		iup.DrawBitmap(ih, pix, width, height, width*4, dx1, dy1, dx2-dx1, dy2-dy1)
		ih.SetAttribute("DRAWIMAGESRCRECT", nil)
	})

	return iup.DEFAULT
}

func (d *display) copyOut(text string) {
	onMain(func() {
		d.copied = text

		clipboard := iup.Clipboard()
		clipboard.SetAttribute("TEXT", text)
		iup.Destroy(clipboard)
	})
}

func (d *display) copyIn() (string, bool) {
	if d.locked.Load() {
		return "", false
	}

	clipboard := iup.Clipboard()
	text := iup.GetAttribute(clipboard, "TEXT")
	iup.Destroy(clipboard)

	if text == "" || text == d.offered || text == d.copied {
		return "", false
	}

	d.offered = text

	return text, true
}

func (d *display) pointer(hidden bool, width, height, hotX, hotY int, rgba []byte) {
	if hidden || width <= 0 || height <= 0 || len(rgba) != width*height*4 {
		name := "ARROW"
		if hidden {
			name = "NONE"
		}

		d.onCanvas(func() { d.canvas.SetAttribute("CURSOR", name) })

		return
	}

	key := sha256.Sum256(fmt.Appendf(rgba[:len(rgba):len(rgba)], "%d %d %d %d", width, height, hotX, hotY))

	d.onCanvas(func() {
		shape, ok := d.cursors[key]
		if !ok {
			shape = iup.ImageRGBA(width, height, rgba)
			shape.SetAttribute("HOTSPOT", fmt.Sprintf("%d:%d", hotX, hotY))

			if d.cursors == nil {
				d.cursors = map[[sha256.Size]byte]iup.Ihandle{}
			}

			d.cursors[key] = shape
		}

		iup.SetAttributeHandle(d.canvas, "CURSOR", shape)
	})
}

func (d *display) snapshot() *image.RGBA {
	d.mu.Lock()
	frame := d.frame
	d.mu.Unlock()

	var img *image.RGBA

	frame(func(pix []byte, width, height int) {
		if len(pix) < width*height*4 || width == 0 || height == 0 {
			return
		}

		img = image.NewRGBA(image.Rect(0, 0, width, height))
		for i := 0; i < width*height*4; i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pix[i+2], pix[i+1], pix[i], 255
		}
	})

	return img
}

func (d *display) saveScreenshot() {
	img := d.snapshot()
	if img == nil {
		return
	}

	home, _ := os.UserHomeDir()
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}

		return r
	}, d.title) + " " + time.Now().Format("2006-01-02 15.04.05") + ".png"

	dlg := iup.FileDlg().SetAttributes(`DIALOGTYPE=SAVE, EXTFILTER="PNG image|*.png|", EXTDEFAULT=png, NOCHANGEDIR=YES`)
	dlg.SetAttribute("TITLE", "Save the screenshot")
	dlg.SetAttribute("FILE", name)

	if pictures := filepath.Join(home, "Pictures"); exists(pictures) {
		dlg.SetAttribute("DIRECTORY", pictures)
	}

	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))
	defer iup.Destroy(dlg)

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

	if dlg.GetInt("STATUS") == -1 {
		return
	}

	file := iup.GetAttribute(dlg, "VALUE")

	f, err := os.Create(file)
	if err == nil {
		err = pngn.Encode(f, img)

		if closed := f.Close(); err == nil {
			err = closed
		}
	}

	if err != nil {
		iup.MessageError(iup.GetHandle("dlg"), "The screenshot was not saved: "+err.Error())

		return
	}

	say("Screenshot saved to " + file)
}

func (d *display) copyScreenshot() {
	img := d.snapshot()
	if img == nil {
		return
	}

	shot := iup.ImageFromImage(img).SetHandle("veza-screenshot")
	clipboard := iup.Clipboard()
	clipboard.SetAttribute("IMAGE", "veza-screenshot")
	iup.Destroy(clipboard)
	iup.Destroy(shot)

	say("Screenshot copied to the clipboard")
}

func (d *display) shots() []action {
	return []action{{"Save a screenshot...", d.saveScreenshot}, {"Copy a screenshot", d.copyScreenshot}}
}
