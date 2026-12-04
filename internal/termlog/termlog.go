// Package termlog writes terminal output to a file as plain text.
package termlog

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	text = iota
	escape
	csi
	osc
	oscEscape
	charset
)

// Writer removes escape sequences and control characters from what is written to it.
type Writer struct {
	// Clock, when set, starts every line with its time.
	Clock func() time.Time

	mu    sync.Mutex
	out   *bufio.Writer
	file  io.Closer
	state int
	line  []byte
	col   int
}

// New returns a Writer on top of w.
func New(w io.Writer) *Writer {
	return &Writer{out: bufio.NewWriter(w)}
}

// Create opens a new log file, creating its directory.
func Create(path string) (*Writer, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}

	w := New(f)
	w.file = f

	return w, nil
}

// Name returns a file name made of a title and a time stamp, safe for every file system.
func Name(title, stamp string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r < ' ', strings.ContainsRune(`/\:*?"<>|`, r):
			return '_'
		}

		return r
	}, strings.TrimSpace(title))

	if clean == "" || clean == "." || clean == ".." {
		clean = "session"
	}

	return clean + "-" + stamp + ".log"
}

func (w *Writer) put(b byte) {
	if w.col < len(w.line) {
		w.line[w.col] = b
	} else {
		w.line = append(w.line, b)
	}

	w.col++
}

func (w *Writer) newline() {
	if w.Clock != nil {
		w.out.WriteString(w.Clock().Format("2006-01-02 15:04:05 "))
	}

	w.out.Write(w.line)
	w.out.WriteByte('\n')
	w.line = w.line[:0]
	w.col = 0
}

// Write takes terminal output; a sequence may be split between calls.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, b := range p {
		switch w.state {
		case text:
			switch {
			case b == 0x1b:
				w.state = escape
			case b == '\n':
				w.newline()
			case b == '\r':
				w.col = 0
			case b == '\b':
				if w.col > 0 {
					w.col--
				}
			case b == '\t' || b >= ' ' && b != 0x7f:
				w.put(b)
			}
		case escape:
			switch b {
			case '[':
				w.state = csi
			case ']', 'P', '^', '_', 'X':
				w.state = osc
			case '(', ')', '*', '+', '#', '%':
				w.state = charset
			default:
				w.state = text
			}
		case csi:
			if b == 'K' {
				w.line = w.line[:min(w.col, len(w.line))]
			}

			if b >= 0x40 && b <= 0x7e {
				w.state = text
			}
		case osc:
			switch b {
			case 0x07:
				w.state = text
			case 0x1b:
				w.state = oscEscape
			}
		case oscEscape:
			if b == '\\' {
				w.state = text
			} else if b != 0x1b {
				w.state = osc
			}
		case charset:
			w.state = text
		}
	}

	return len(p), nil
}

// Sync writes the finished lines to the file and keeps an unfinished one.
func (w *Writer) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.out.Flush()
}

// Flush writes what is buffered, including an unfinished line.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(w.line) > 0 {
		if w.Clock != nil {
			w.out.WriteString(w.Clock().Format("2006-01-02 15:04:05 "))
		}

		w.out.Write(w.line)
		w.line = w.line[:0]
		w.col = 0
	}

	return w.out.Flush()
}

// Close flushes and closes the file.
func (w *Writer) Close() error {
	err := w.Flush()

	if w.file != nil {
		if e := w.file.Close(); err == nil {
			err = e
		}
	}

	return err
}
