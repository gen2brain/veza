package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gen2brain/veza/internal/expect"
	"github.com/gen2brain/veza/internal/store"
	"github.com/gen2brain/veza/internal/subst"
)

const commandLimit = 10 * time.Second

func shell(ctx context.Context, command string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "cmd", "/c", command)
	}

	return exec.CommandContext(ctx, "sh", "-c", command)
}

func variables(n *store.Node, host string, port int, userName string) subst.Lookup {
	return func(kind, argument string) (string, bool, error) {
		switch kind {
		case "IP", "HOST":
			return host, true, nil
		case "PORT":
			return strconv.Itoa(port), true, nil
		case "USER":
			return userName, true, nil
		case "NAME", "TITLE":
			return n.Name, true, nil
		case "UUID":
			return n.ID, true, nil
		case "DATE":
			return time.Now().Format("2006-01-02"), true, nil
		case "TIME":
			return time.Now().Format("15:04:05"), true, nil
		case "GV":
			value, ok := settings.Variables[argument]
			if !ok {
				return "", true, errors.New("there is no such variable in the preferences")
			}

			return value, true, nil
		case "ENV":
			return os.Getenv(argument), true, nil
		case "PASS":
			if n.Resolve().Password == store.KeePass {
				value, err := keepassPassword(n, askHere)

				return value, true, err
			}

			if owner := n.PasswordOwner(); owner != nil {
				if value, err := savedPassword(owner.ID); err == nil {
					return value, true, nil
				}
			}

			value, ok := askText("Password", "Password for "+n.Name, true)
			if !ok {
				return "", true, context.Canceled
			}

			return value, true, nil
		case "ASK":
			value, ok := askText(n.Name, argument, false)
			if !ok {
				return "", true, context.Canceled
			}

			return value, true, nil
		case "CMD":
			ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
			defer cancel()

			out, err := shell(ctx, argument).Output()
			if err != nil {
				return "", true, err
			}

			return strings.TrimRight(string(out), "\r\n"), true, nil
		}

		return "", false, nil
	}
}

type automation struct {
	rules  []expect.Rule
	before string
	after  string
}

func automate(n *store.Node, host string, port int, userName string) (automation, error) {
	lookup := variables(n, host, port, userName)

	var (
		a   automation
		err error
	)

	rules, before, after := n.Automation()

	if a.before, err = subst.Expand(before, lookup); err != nil {
		return a, err
	}

	if a.after, err = subst.Expand(after, lookup); err != nil {
		return a, err
	}

	for _, r := range rules {
		if r.Send, err = subst.Expand(r.Send, lookup); err != nil {
			return a, err
		}

		a.rules = append(a.rules, r)
	}

	return a, nil
}

func runLocal(ctx context.Context, t *streamTab, what, command string) error {
	if strings.TrimSpace(command) == "" {
		return nil
	}

	t.print(fmt.Sprintf("\033[2m%s: %s\033[0m\r\n", what, command))

	out, err := shell(ctx, command).CombinedOutput()
	if len(out) > 0 {
		t.print(crlf(string(out)))
	}

	if err != nil {
		return errors.New(what + " failed: " + err.Error())
	}

	return nil
}
