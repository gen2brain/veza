package main

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/gen2brain/veza/internal/prefs"
	"github.com/gen2brain/veza/internal/store"
)

func quickNode(text, protocol string) (*store.Node, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("type user@host or user@host:port")
	}

	n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: text}
	n.Protocol = protocol

	if scheme, rest, ok := strings.Cut(text, "://"); ok {
		if !slices.Contains(prefs.QuickProtocols, strings.ToLower(scheme)) {
			return nil, fmt.Errorf("%s is not a protocol; use %s", scheme, strings.Join(prefs.QuickProtocols, ", "))
		}

		n.Protocol, text = strings.ToLower(scheme), rest
	}

	if user, rest, ok := strings.Cut(text, "@"); ok {
		n.User, text = user, rest
	}

	host, port, err := net.SplitHostPort(text)
	if err != nil {
		host = strings.Trim(text, "[]")
	} else {
		n.Port, err = strconv.Atoi(port)
		if err != nil || n.Port < 1 || n.Port > 65535 {
			return nil, errors.New("the port must be a number from 1 to 65535")
		}
	}

	if host == "" || strings.ContainsAny(host, " \t/") {
		return nil, errors.New("type user@host or user@host:port")
	}

	n.Host = host

	return n, nil
}
