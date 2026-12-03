package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/serial"
	"github.com/gen2brain/veza/internal/store"
)

func serialTitle(s store.Settings) string {
	baud, framing := s.Baud, s.Framing
	if baud == 0 {
		baud = serial.DefaultBaud
	}

	if framing == "" {
		framing = serial.DefaultFraming
	}

	return fmt.Sprintf("%s at %d %s", s.Device, baud, framing)
}

func openSerial(n *store.Node, with launch) *streamTab {
	resolved := n.Resolve()

	if resolved.Device == "" {
		iup.MessageError(iup.GetHandle("dlg"), "The connection has no serial device.")

		return nil
	}

	if !keepassReady(n) {
		return nil
	}

	options, err := sessionOptions(n, resolved.Device, 0, loginUser(n))
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			iup.MessageError(iup.GetHandle("dlg"), err.Error())
		}

		return nil
	}

	options.launch = with
	options.breaks = true

	return openStream(n.Name, options, func(ctx context.Context, t *streamTab) (stream, error) {
		t.print("Opening " + serialTitle(resolved) + "...\r\n")

		return serial.Open(resolved.Device, resolved.Baud, resolved.Framing)
	})
}
