package main

import (
	"bytes"
	"context"
	"io"
	"sync"

	"github.com/gen2brain/iup-go/iup"
)

const (
	pendingLimit = 4 << 20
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

	input chan func(stream)
}

func openStream(title string, start func(ctx context.Context, t *streamTab) (stream, error)) {
	term := iup.Terminal().SetAttributes("EXPAND=YES, SCROLLBACKLINES=10000")

	ctx, cancel := context.WithCancel(context.Background())

	t := &streamTab{session: &session{title: title, view: term}, term: term, cancel: cancel, input: make(chan func(stream), inputQueue)}
	t.room = sync.NewCond(&t.mu)
	t.close = t.stop

	term.SetCallback("INPUT_CB", iup.TerminalInputFunc(func(_ iup.Ihandle, data []byte) int {
		data = bytes.Clone(data)
		t.send(func(s stream) { s.Write(data) })

		return iup.DEFAULT
	}))
	term.SetCallback("TERMSIZE_CB", iup.TerminalSizeFunc(func(_ iup.Ihandle, cols, rows int) int {
		t.send(func(s stream) { s.Resize(cols, rows) })

		return iup.DEFAULT
	}))
	term.SetCallback("TITLECHANGED_CB", iup.TerminalTitleChangedFunc(func(_ iup.Ihandle, text string) int {
		if text != "" {
			t.title = text
			retitle(t.session)
		}

		return iup.DEFAULT
	}))

	addSession(t.session)

	go t.run(ctx, start)
}

func (t *streamTab) send(f func(stream)) {
	select {
	case t.input <- f:
	default:
	}
}

func (t *streamTab) size() (int, int) {
	return t.term.GetInt("COLUMNS"), t.term.GetInt("LINES")
}

func (t *streamTab) run(ctx context.Context, start func(ctx context.Context, t *streamTab) (stream, error)) {
	s, err := start(ctx, t)
	if err != nil {
		if ctx.Err() == nil {
			t.print("\r\n\033[31m" + err.Error() + "\033[0m\r\n")
		}

		return
	}

	defer s.Close()

	onMain(func() {
		if pos := position(t.session); pos >= 0 && pos == iup.GetHandle("tabs").GetInt("VALUEPOS") {
			iup.SetFocus(t.term)
		}
	})

	done := make(chan struct{})

	go func() {
		defer close(done)

		buf := make([]byte, 32<<10)

		for {
			n, err := s.Read(buf)
			if n > 0 {
				t.output(buf[:n])
			}

			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case f := <-t.input:
			f(s)
		case <-done:
			t.print("\r\n\033[33mThe connection is closed.\033[0m\r\n")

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
	t.pending = nil
	t.scheduled = false
	closed := t.closed
	t.room.Broadcast()
	t.mu.Unlock()

	if closed || len(data) == 0 {
		return
	}

	t.term.SetAttribute("WRITE", string(bytes.ReplaceAll(data, []byte{0}, nil)))
}

func (t *streamTab) stop() {
	t.mu.Lock()
	t.closed = true
	t.room.Broadcast()
	t.mu.Unlock()

	t.cancel()
}
