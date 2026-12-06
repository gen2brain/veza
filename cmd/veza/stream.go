package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/expect"
	"github.com/gen2brain/veza/internal/script"
	"github.com/gen2brain/veza/internal/sshconn"
	"github.com/gen2brain/veza/internal/store"
	"github.com/gen2brain/veza/internal/subst"
	"github.com/gen2brain/veza/internal/termlog"
)

const (
	pendingLimit = 4 << 20
	writeLimit   = 256 << 10
	inputQueue   = 256
)

type stream interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

type streamTab struct {
	*session

	term   iup.Ihandle
	cancel context.CancelFunc

	mu        sync.Mutex
	room      *sync.Cond
	pending   []byte
	scheduled bool
	closed    bool

	input     chan func(stream)
	wake      chan struct{}
	connected atomic.Bool
	log       *termlog.Writer

	pane    *filePane
	holder  iup.Ihandle
	opening bool

	taps  []*script.Tap
	ctx   context.Context
	ready chan error
	fill  func(text string) (string, error)
}

type streamOptions struct {
	reconnect bool
	logFile   string
	node      *store.Node
	facts     func() [][2]string
	remote    func() *sshconn.Client
	cluster   string
	breaks    bool
	macros    []store.Macro
	lookup    subst.Lookup
	automation
	launch
}

type launch struct {
	background bool
	tap        *script.Tap
}

const (
	retryFirst = 3 * time.Second
	retryLimit = time.Minute
)

func openStream(title string, options streamOptions, start func(ctx context.Context, t *streamTab) (stream, error)) *streamTab {
	var term iup.Ihandle

	if !options.background {
		term = iup.Terminal().SetAttributes("EXPAND=YES, VISIBLECOLUMNS=20, VISIBLELINES=4")
		styleTerminal(term, options.node)
	}

	ctx, cancel := context.WithCancel(context.Background())

	t := &streamTab{session: &session{name: title, view: term, icon: "terminal"}, term: term, cancel: cancel, input: make(chan func(stream), inputQueue), wake: make(chan struct{}, 1)}
	t.room = sync.NewCond(&t.mu)
	t.close = t.stop
	t.cluster = options.cluster
	t.node = options.node
	t.ctx = ctx
	t.ready = make(chan error, 1)
	t.fill = options.fill
	t.play = func(name string) { go t.runScript(t.ctx, name) }
	t.scripted = func(ctx context.Context) *script.Session {
		s, release := t.scriptSession(nil)
		context.AfterFunc(ctx, release)
		s.Kind = "terminal"

		return s
	}
	t.act = t.runAction
	t.alerts = !options.background

	if options.logFile != "" {
		t.flags = func() []string { return []string{"logging"} }
	}

	if options.tap != nil {
		t.taps = []*script.Tap{options.tap}
	}

	if options.node != nil {
		t.onConnect = options.node.Script
	}
	t.remote = options.remote

	if options.remote != nil && !options.background {
		t.holder = iup.Vbox()
		t.view = iup.Split(term, t.holder).SetAttributes("ORIENTATION=VERTICAL, VALUE=1000, BARSIZE=0, AUTOHIDE=YES")
		t.focus = term
		t.files = t.toggleFiles
		t.close = func() {
			if t.pane != nil {
				t.pane.shut()
			}

			t.stop()
		}

		term.SetCallback("DIRCHANGED_CB", iup.TerminalDirChangedFunc(func(_ iup.Ihandle, dir string) int {
			if t.pane != nil {
				t.pane.track(dir, iup.GetAttribute(term, "CURRENTHOST"))
			}

			return iup.DEFAULT
		}))
	}
	t.facts = func() [][2]string {
		var rows [][2]string

		if options.facts != nil {
			rows = options.facts()
		}

		if options.logFile != "" {
			rows = append(rows, [2]string{"Session log", options.logFile})
		}

		return rows
	}
	t.macros = options.macros
	t.lookup = options.lookup
	t.compose()
	t.typeIn = func(data []byte) {
		if t.connected.Load() {
			data = bytes.Clone(data)
			t.send(func(s stream) { s.Write(data) })
		}
	}

	if options.background {
		go t.run(ctx, options, start)

		return t
	}

	term.SetCallback("INPUT_CB", iup.TerminalInputFunc(func(_ iup.Ihandle, data []byte) int {
		if !t.connected.Load() {
			if bytes.ContainsAny(data, "\r\n") {
				t.again()
			}

			return iup.DEFAULT
		}

		t.typeIn(data)

		switch iup.GetAttribute(term, "INPUTSOURCE") {
		case "KEY", "PASTE":
			mirror(t.session, data)
		}

		return iup.DEFAULT
	}))
	term.SetCallback("BELL_CB", bellCallback(t.session))
	term.SetCallback("TERMSIZE_CB", iup.TerminalSizeFunc(func(_ iup.Ihandle, cols, rows int) int {
		t.dims.Store(fmt.Sprintf("%d×%d", cols, rows))
		t.send(func(s stream) { s.Resize(cols, rows) })

		return iup.DEFAULT
	}))
	term.SetCallback("TITLECHANGED_CB", iup.TerminalTitleChangedFunc(func(_ iup.Ihandle, text string) int {
		if text != "" {
			t.window = text
			t.compose()
			retitle(t.session)
		}

		return iup.DEFAULT
	}))

	if options.breaks {
		t.actions = []action{{"Send break", func() {
			t.send(func(s stream) {
				if line, ok := s.(interface{ Break() error }); ok {
					line.Break()
				}
			})
		}}}
	}

	addSession(t.session)

	go t.run(ctx, options, start)

	return t
}

func (t *streamTab) signal(err error) {
	select {
	case t.ready <- err:
	default:
	}
}

func (t *streamTab) again() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *streamTab) send(f func(stream)) {
	select {
	case t.input <- f:
	default:
	}
}

func (t *streamTab) sendWait(ctx context.Context, f func(stream)) error {
	select {
	case t.input <- f:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *streamTab) size() (int, int) {
	if t.term == 0 {
		return 80, 24
	}

	return t.term.GetInt("COLUMNS"), t.term.GetInt("LINES")
}

func (t *streamTab) run(ctx context.Context, options streamOptions, start func(ctx context.Context, t *streamTab) (stream, error)) {
	if options.logFile != "" {
		log, err := termlog.Create(options.logFile)
		if err != nil {
			t.print("\033[31mThe session log was not opened: " + err.Error() + "\033[0m\r\n")
		} else {
			if settings.LogTimes {
				log.Clock = time.Now
			}

			t.mu.Lock()
			t.log = log
			t.mu.Unlock()

			t.print("\033[2mSession log: " + options.logFile + "\033[0m\r\n")

			defer log.Close()
		}
	}

	delay := retryFirst
	lost := false
	retrying := false

	for {
		began := time.Now()
		dropped := false

		var s stream

		t.setPhase("connecting")

		if options.before != "" {
			t.print(fmt.Sprintf("\033[2mBefore: %s\033[0m\r\n", options.shown[0]))
		}

		stopBefore, err := options.runBefore(ctx, &output{print: func(text string) { t.print(crlf(text)) }})
		if err == nil {
			s, err = start(ctx, t)

			if err != nil {
				stopBefore()
			} else {
				t.keep.proven()
			}
		}

		if err != nil {
			if ctx.Err() != nil {
				t.signal(ctx.Err())

				return
			}

			t.setPhase("failed")
			t.signal(err)
			t.print("\r\n\033[31m" + err.Error() + "\033[0m\r\n")
		} else {
			if lost {
				t.tell("Connected again", nil, nil)
			}

			t.serve(ctx, s, options.rules, options.fill)

			if ctx.Err() != nil {
				s.Close()
				stopBefore()

				go runLocal(context.WithoutCancel(ctx), t, "After", options.after, options.shown[1])

				return
			}

			if d, ok := s.(interface{ Dropped() bool }); ok {
				dropped = d.Dropped()
			}

			s.Close()

			lost = dropped

			if dropped {
				t.setPhase("connection lost")
				t.print("\r\n\033[33mThe connection was lost.\033[0m\r\n")
				t.tell("The connection was lost", []string{"Connect again"}, func(action int) {
					if action == 1 {
						t.again()
					}
				})
			} else {
				t.setPhase("ended")
				t.print("\r\n\033[33mThe session has ended.\033[0m\r\n")
				t.tell("The session has ended", nil, nil)
			}
		}

		if err == nil {
			stopBefore()

			if failed := runLocal(ctx, t, "After", options.after, options.shown[1]); failed != nil {
				t.print("\033[31m" + failed.Error() + "\033[0m\r\n")
			}
		}

		t.flushLog()

		if t.term == 0 {
			t.stop()

			return
		}

		if time.Since(began) > retryLimit {
			delay = retryFirst
		}

		var timer <-chan time.Time

		retrying = options.reconnect && (dropped || unreachable(err) || retrying && err != nil && !errors.Is(err, context.Canceled))

		if retrying {
			t.print(fmt.Sprintf("\033[2mReconnecting in %d seconds, press Enter to do it now.\033[0m\r\n", int(delay.Seconds())))
			t.retryAfter(delay)
			timer = time.After(delay)
			delay = min(2*delay, retryLimit)
		} else {
			t.print("\033[2mPress Enter to connect again.\033[0m\r\n")
		}

		select {
		case <-t.wake:
		default:
		}

		select {
		case <-t.wake:
		case <-timer:
		case <-ctx.Done():
			return
		}
	}
}

func unreachable(err error) bool {
	var dial *net.OpError

	return sshconn.Unreachable(err) || errors.As(err, &dial) && dial.Op == "dial"
}

func (t *streamTab) flushLog() {
	t.mu.Lock()
	log := t.log
	t.mu.Unlock()

	if log != nil {
		log.Flush()
	}
}

func (t *streamTab) serve(ctx context.Context, s stream, rules []expect.Rule, fill func(text string) (string, error)) {
	matcher, _ := expect.New(rules)

	var guard sync.Mutex

	t.connected.Store(true)
	t.since.Store(time.Now().Unix())
	t.signal(nil)

	running, stop := context.WithCancel(ctx)
	defer stop()

	if t.onConnect != "" {
		go t.runScript(running, t.onConnect)
	}

	t.hooks(running)

	defer func() {
		t.connected.Store(false)
		t.since.Store(0)
		t.fire("disconnect")

		onMain(func() {
			if t.pane != nil && position(t.session) >= 0 {
				t.toggleFiles()
			}
		})
	}()

	for {
		select {
		case <-t.input:
			continue
		default:
		}

		break
	}

	onMain(func() {
		if pos := position(t.session); pos >= 0 && pos == iup.GetHandle("tabs").GetInt("VALUEPOS") {
			iup.SetFocus(t.term)
		}

		cols, rows := t.size()
		t.send(func(s stream) { s.Resize(cols, rows) })
	})

	done := make(chan struct{})

	var heard atomic.Int64

	go func() {
		defer close(done)

		buf := make([]byte, 32<<10)

		for {
			n, err := s.Read(buf)
			if n > 0 {
				t.output(buf[:n])
				t.feedTaps(buf[:n])

				if !t.fresh.Swap(true) {
					onMain(func() { markFresh(t.session) })
				}
				heard.Store(time.Now().Unix())

				if t.alertOutput.Load() && !t.alerted.Swap(true) {
					t.tell("New output", nil, nil)
				}

				guard.Lock()
				sends := matcher.Feed(buf[:n])
				guard.Unlock()

				for _, text := range sends {
					if fill != nil {
						filled, err := fill(string(text))
						if err != nil {
							if !errors.Is(err, context.Canceled) {
								t.print("\r\n\033[31mExpect: " + err.Error() + "\033[0m\r\n")
							}

							continue
						}

						text = []byte(filled)
					}

					if t.sendWait(running, func(s stream) { s.Write(text) }) != nil {
						return
					}
				}
			}

			if err != nil {
				return
			}
		}
	}()

	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	for {
		select {
		case f := <-t.input:
			f(s)
		case <-tick.C:
			if last := heard.Load(); t.alertSilence.Load() && last > 0 && time.Now().Unix()-last >= silence && heard.CompareAndSwap(last, 0) {
				t.tell(fmt.Sprintf("No output for %d seconds", silence), nil, nil)
			}

			guard.Lock()
			waiting := matcher.Waiting()
			expired := matcher.Expired()
			guard.Unlock()

			if expired {
				t.print("\r\n\033[2mExpect gave up waiting for " + waiting + "\033[0m\r\n")
			}
		case <-done:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (t *streamTab) print(text string) {
	t.output([]byte(text))
}

func (t *streamTab) output(data []byte) {
	t.mu.Lock()

	for len(t.pending) > pendingLimit && !t.closed {
		t.room.Wait()
	}

	if t.closed {
		t.mu.Unlock()

		return
	}

	if t.log != nil {
		t.log.Write(data)
	}

	if t.term == 0 {
		t.mu.Unlock()

		return
	}

	t.pending = append(t.pending, data...)
	schedule := !t.scheduled
	t.scheduled = true
	t.mu.Unlock()

	if schedule {
		onMain(t.flush)
	}
}

func (t *streamTab) flush() {
	t.mu.Lock()
	data := t.pending
	if len(data) > writeLimit {
		data = data[:writeLimit]
	}

	t.pending = t.pending[len(data):]
	t.scheduled = len(t.pending) > 0
	more := t.scheduled
	closed := t.closed
	log := t.log
	t.room.Broadcast()
	t.mu.Unlock()

	if log != nil {
		log.Sync()
	}

	if closed {
		return
	}

	if more {
		onMain(t.flush)
	}

	if len(data) == 0 {
		return
	}

	t.term.SetAttribute("WRITEDATASIZE", len(data))
	t.term.SetAttribute("WRITEDATA", uintptr(unsafe.Pointer(&data[0])))
	runtime.KeepAlive(data)
}

func (t *streamTab) stop() {
	t.mu.Lock()
	t.closed = true
	taps := t.taps
	t.room.Broadcast()
	t.mu.Unlock()

	for _, tap := range taps {
		tap.Close()
	}

	t.cancel()
}
