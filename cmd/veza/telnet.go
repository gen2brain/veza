package main

import (
	"context"
	"fmt"
	"net"
	"strconv"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
	"github.com/gen2brain/veza/internal/telnet"
)

func openTelnet(n *store.Node) {
	settings := n.Resolve()

	if settings.Host == "" {
		iup.MessageError(iup.GetHandle("dlg"), "The connection has no host.")

		return
	}

	address := net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port))

	openStream(n.Name, sessionOptions(n), func(ctx context.Context, t *streamTab) (stream, error) {
		t.print(fmt.Sprintf("Connecting to %s with Telnet...\r\n", address))

		size := askMain(func() [2]int {
			cols, rows := t.size()

			return [2]int{cols, rows}
		})

		return telnet.Dial(ctx, address, telnet.Options{Term: termName, Cols: size[0], Rows: size[1], User: settings.User})
	})
}
