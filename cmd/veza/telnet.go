package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
	"github.com/gen2brain/veza/internal/telnet"
)

func openTelnet(n *store.Node, with launch) *streamTab {
	settings := n.Resolve()

	if settings.Host == "" {
		iup.MessageError(iup.GetHandle("dlg"), "The connection has no host.")

		return nil
	}

	if !keepassReady(n) {
		return nil
	}

	settings.User = loginUser(n)

	address := net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port))

	options, err := sessionOptions(n, settings.Host, settings.Port, settings.User)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			iup.MessageError(iup.GetHandle("dlg"), err.Error())
		}

		return nil
	}

	options.launch = with

	return openStream(n.Name, options, func(ctx context.Context, t *streamTab) (stream, error) {
		t.print(fmt.Sprintf("Connecting to %s with Telnet...\r\n", address))

		size := askMain(func() [2]int {
			cols, rows := t.size()

			return [2]int{cols, rows}
		})

		return telnet.Dial(ctx, address, telnet.Options{Term: termName, Cols: size[0], Rows: size[1], User: settings.User})
	})
}
