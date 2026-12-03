// Package serial opens serial lines for terminal sessions.
package serial

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"go.bug.st/serial"
)

// Framings in the order they are offered.
var Framings = []string{"8N1", "7E1", "7O1", "8E1", "8O1", "8N2", "7N2"}

// Bauds in the order they are offered.
var Bauds = []int{300, 1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600}

const (
	// DefaultBaud is the speed of a line that sets none.
	DefaultBaud = 9600
	// DefaultFraming is the framing of a line that sets none.
	DefaultFraming = "8N1"
)

const breakTime = 250 * time.Millisecond

// Port is an open serial line.
type Port struct {
	port    serial.Port
	closed  atomic.Bool
	dropped atomic.Bool
}

func mode(baud int, framing string) (*serial.Mode, error) {
	if baud == 0 {
		baud = DefaultBaud
	}

	if framing == "" {
		framing = DefaultFraming
	}

	framing = strings.ToUpper(framing)
	if len(framing) != 3 || baud < 0 {
		return nil, fmt.Errorf("serial: bad framing %q", framing)
	}

	m := &serial.Mode{BaudRate: baud, DataBits: int(framing[0] - '0')}
	if m.DataBits < 5 || m.DataBits > 8 {
		return nil, fmt.Errorf("serial: bad framing %q", framing)
	}

	switch framing[1] {
	case 'N':
		m.Parity = serial.NoParity
	case 'E':
		m.Parity = serial.EvenParity
	case 'O':
		m.Parity = serial.OddParity
	case 'M':
		m.Parity = serial.MarkParity
	case 'S':
		m.Parity = serial.SpaceParity
	default:
		return nil, fmt.Errorf("serial: bad framing %q", framing)
	}

	switch framing[2] {
	case '1':
		m.StopBits = serial.OneStopBit
	case '2':
		m.StopBits = serial.TwoStopBits
	default:
		return nil, fmt.Errorf("serial: bad framing %q", framing)
	}

	return m, nil
}

// Open opens the device at the speed and framing given, such as 115200 and "8N1"; zero values take the defaults.
func Open(device string, baud int, framing string) (*Port, error) {
	m, err := mode(baud, framing)
	if err != nil {
		return nil, err
	}

	port, err := serial.Open(device, m)
	if err != nil {
		return nil, fmt.Errorf("serial: %s: %w", device, err)
	}

	return &Port{port: port}, nil
}

// Devices returns the serial devices of the system.
func Devices() []string {
	list, _ := serial.GetPortsList()

	return list
}

// Read reads what arrived on the line.
func (p *Port) Read(b []byte) (int, error) {
	for {
		n, err := p.port.Read(b)
		if err != nil && !p.closed.Load() {
			p.dropped.Store(true)
		}

		if n > 0 || err != nil {
			return n, err
		}
	}
}

// Write sends bytes down the line.
func (p *Port) Write(b []byte) (int, error) { return p.port.Write(b) }

// Resize does nothing: a serial line carries no window size.
func (p *Port) Resize(cols, rows int) error { return nil }

// Break holds the line in the break state for a quarter of a second.
func (p *Port) Break() error { return p.port.Break(breakTime) }

// Dropped tells whether the line failed before Close, as when an adapter is unplugged.
func (p *Port) Dropped() bool { return p.dropped.Load() }

// Close closes the line.
func (p *Port) Close() error {
	p.closed.Store(true)

	return p.port.Close()
}
