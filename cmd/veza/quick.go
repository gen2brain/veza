package main

import (
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/gen2brain/veza/internal/store"
)

func quickNode(text string) (*store.Node, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("type user@host or user@host:port")
	}

	n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: text}
	n.Protocol = "ssh"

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
