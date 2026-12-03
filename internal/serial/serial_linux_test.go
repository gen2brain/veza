package serial

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestLine(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}

	defer master.Close()

	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}

	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}

	p, err := Open(fmt.Sprintf("/dev/pts/%d", number), 115200, "8N1")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := p.Write([]byte("to the device")); err != nil {
		t.Fatal(err)
	}

	got := make([]byte, 13)
	if _, err := io.ReadFull(master, got); err != nil || string(got) != "to the device" {
		t.Fatalf("device read %q, %v", got, err)
	}

	master.Write([]byte{'a', 0, 0xff, 'z'})

	back := make([]byte, 4)
	if _, err := io.ReadFull(p, back); err != nil || !bytes.Equal(back, []byte{'a', 0, 0xff, 'z'}) {
		t.Fatalf("line read %v, %v", back, err)
	}

	done := make(chan error, 1)

	go func() {
		_, err := p.Read(back)
		done <- err
	}()

	time.Sleep(50 * time.Millisecond)
	p.Close()

	select {
	case err := <-done:
		if err == nil || p.Dropped() {
			t.Errorf("after Close: %v, dropped %v", err, p.Dropped())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Read did not return after Close")
	}
}
