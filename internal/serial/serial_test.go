package serial

import (
	"testing"

	"go.bug.st/serial"
)

func TestMode(t *testing.T) {
	m, err := mode(0, "")
	if err != nil || m.BaudRate != 9600 || m.DataBits != 8 || m.Parity != serial.NoParity || m.StopBits != serial.OneStopBit {
		t.Fatalf("defaults: %+v, %v", m, err)
	}

	m, err = mode(115200, "7e2")
	if err != nil || m.BaudRate != 115200 || m.DataBits != 7 || m.Parity != serial.EvenParity || m.StopBits != serial.TwoStopBits {
		t.Fatalf("7E2: %+v, %v", m, err)
	}

	for _, f := range Framings {
		if _, err := mode(9600, f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}

	for _, bad := range []string{"9N1", "8X1", "8N3", "8N", "8N11"} {
		if _, err := mode(9600, bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}

	if _, err := Open("/nonexistent/line", 0, ""); err == nil {
		t.Error("a missing device opened")
	}
}
