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
	"sync"
	"sync/atomic"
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

func variables(n *store.Node, host string, port int, userName string, background bool) subst.Lookup {
	ask := askText
	unlock := asker(askHere)

	if background {
		unlock = askFromSession
		ask = func(title, label string, secret bool) (string, bool) {
			return askMain(func() answer {
				v, ok := askText(title, label, secret)

				return answer{v, ok}
			}).unpack()
		}
	}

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
				value, err := keepassPassword(n, unlock)

				return value, true, err
			}

			if owner := n.PasswordOwner(); owner != nil {
				if value, err := savedPassword(owner.ID); err == nil {
					return value, true, nil
				}
			}

			value, ok := ask("Password", "Password for "+n.Name, true)
			if !ok {
				return "", true, context.Canceled
			}

			return value, true, nil
		case "ASK":
			value, ok := ask(n.Name, argument, false)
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
	fill   func(text string) (string, error)
	before string
	after  string
	keep   bool
	wait   time.Duration
}

type output struct {
	mu    sync.Mutex
	tail  []byte
	print func(text string)
	quiet atomic.Bool
}

const tailSize = 400

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	o.tail = append(o.tail, p...)
	if len(o.tail) > tailSize {
		o.tail = o.tail[len(o.tail)-tailSize:]
	}
	o.mu.Unlock()

	if o.print != nil && !o.quiet.Load() {
		o.print(string(p))
	}

	return len(p), nil
}

func (o *output) last() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	lines := strings.Split(strings.TrimSpace(string(o.tail)), "\n")

	return strings.TrimSpace(lines[len(lines)-1])
}

func noStop() {}

func (a automation) runBefore(ctx context.Context, out *output) (stop func(), err error) {
	if strings.TrimSpace(a.before) == "" {
		return noStop, nil
	}

	failed := func(err error) error {
		if line := out.last(); line != "" {
			return fmt.Errorf("Before failed: %w: %s", err, line)
		}

		return fmt.Errorf("Before failed: %w", err)
	}

	if !a.keep {
		run, cancel := ctx, context.CancelFunc(noStop)
		if a.wait > 0 {
			run, cancel = context.WithTimeout(ctx, a.wait)
		}
		defer cancel()

		cmd := shell(run, a.before)
		ownGroup(cmd)
		cmd.Stdout, cmd.Stderr = out, out

		err := cmd.Run()

		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case run.Err() != nil:
			return nil, fmt.Errorf("Before did not finish in %d seconds", int(a.wait.Seconds()))
		case err != nil:
			return nil, failed(err)
		}

		return noStop, nil
	}

	run, cancel := context.WithCancel(ctx)

	cmd := shell(run, a.before)
	ownGroup(cmd)
	cmd.Stdout, cmd.Stderr = out, out

	if err := cmd.Start(); err != nil {
		cancel()

		return nil, failed(err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var once sync.Once

	stop = func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}

	if a.wait <= 0 {
		out.quiet.Store(true)

		return stop, nil
	}

	select {
	case err := <-done:
		cancel()

		if err != nil {
			return nil, failed(err)
		}

		return noStop, nil
	case <-time.After(a.wait):
		out.quiet.Store(true)

		return stop, nil
	case <-ctx.Done():
		stop()

		return nil, ctx.Err()
	}
}

func automate(n *store.Node, host string, port int, userName string) (automation, error) {
	lookup := variables(n, host, port, userName, false)
	later := variables(n, host, port, userName, true)

	var (
		a   automation
		err error
	)

	rules, before, after := n.Automation()
	if rules == nil {
		rules, _ = store.ParseExpect(settings.Expect)
	}

	if a.before, err = subst.Expand(before, lookup); err != nil {
		return a, err
	}

	if a.after, err = subst.Expand(after, lookup); err != nil {
		return a, err
	}

	a.rules = rules
	a.fill = func(text string) (string, error) { return subst.Expand(text, later) }

	keep, wait := n.BeforeOptions()
	a.keep, a.wait = keep, time.Duration(wait)*time.Second

	return a, nil
}

func allMacros(n *store.Node) []store.Macro {
	common, _ := store.ParseMacros(settings.Macros)
	own := n.AllMacros()

	var out []store.Macro

next:
	for _, m := range common {
		for _, o := range own {
			if o.Name == m.Name {
				continue next
			}
		}

		out = append(out, m)
	}

	return append(out, own...)
}

func runLocal(ctx context.Context, t *streamTab, what, command string) error {
	if strings.TrimSpace(command) == "" {
		return nil
	}

	t.print(fmt.Sprintf("\033[2m%s: %s\033[0m\r\n", what, command))

	cmd := shell(ctx, command)
	ownGroup(cmd)

	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		t.print(crlf(string(out)))
	}

	if err != nil {
		return errors.New(what + " failed: " + err.Error())
	}

	return nil
}
