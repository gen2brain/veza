package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gen2brain/h264/avc"
	"github.com/gen2brain/hwdec"
	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/expect"
	"github.com/gen2brain/veza/internal/prefs"
	"github.com/gen2brain/veza/internal/script"
	"github.com/gen2brain/veza/internal/sshconn"
	"github.com/gen2brain/veza/internal/store"
)

const testWidth, testHeight = 64, 48

func testUnits(t *testing.T) ([][]byte, []byte) {
	stream, err := os.ReadFile("testdata/moving.264")
	if err != nil {
		t.Fatal(err)
	}

	want, err := os.ReadFile("testdata/moving.yuv")
	if err != nil {
		t.Fatal(err)
	}

	var units [][]byte

	start := 0

	for i := 0; i+4 <= len(stream); i++ {
		if !bytes.Equal(stream[i:i+4], []byte{0, 0, 0, 1}) && !(bytes.Equal(stream[i:i+3], []byte{0, 0, 1}) && (i == 0 || stream[i-1] != 0)) {
			continue
		}

		head := i + 4
		if stream[i+2] == 1 {
			head = i + 3
		}

		if kind := stream[head] & 0x1F; kind == 1 || kind == 5 {
			end := len(stream)

			for j := head; j+3 <= len(stream); j++ {
				if bytes.Equal(stream[j:j+3], []byte{0, 0, 1}) {
					end = j
					if stream[j-1] == 0 {
						end--
					}

					break
				}
			}

			units = append(units, stream[start:end])
			start = end
		}
	}

	if len(units) != len(want)/(testWidth*testHeight*3/2) {
		t.Fatalf("%d access units for %d frames", len(units), len(want)/(testWidth*testHeight*3/2))
	}

	return units, want
}

func sameAsFFmpeg(t *testing.T, i int, pic *image.YCbCr, want []byte) {
	t.Helper()

	const width, height = testWidth, testHeight

	if pic.Rect.Dx() != width || pic.Rect.Dy() != height {
		t.Fatalf("frame %d is %v", i, pic.Rect)
	}

	ref := want[i*width*height*3/2:]

	for y := range height {
		if !bytes.Equal(pic.Y[y*pic.YStride:y*pic.YStride+width], ref[y*width:(y+1)*width]) {
			t.Fatalf("frame %d: luma row %d differs from FFmpeg", i, y)
		}
	}

	for y := range height / 2 {
		cb := ref[width*height+y*width/2:]
		cr := ref[width*height*5/4+y*width/2:]

		if !bytes.Equal(pic.Cb[y*pic.CStride:y*pic.CStride+width/2], cb[:width/2]) || !bytes.Equal(pic.Cr[y*pic.CStride:y*pic.CStride+width/2], cr[:width/2]) {
			t.Fatalf("frame %d: chroma row %d differs from FFmpeg", i, y)
		}
	}
}

func TestAVCDecoder(t *testing.T) {
	units, want := testUnits(t)

	settings.HardwareVideo = false
	dec, _ := newH264(new(h264Counts))()
	defer dec.Close()

	for i, unit := range units {
		pic, err := dec.Decode(unit)
		if err != nil || pic == nil {
			t.Fatalf("frame %d: %v, picture %v", i, err, pic != nil)
		}

		sameAsFFmpeg(t, i, pic, want)
	}

	if len(avc.SplitAnnexB(units[0])) < 3 {
		t.Error("the first access unit should carry the parameter sets")
	}
}

type fakeSlices struct {
	begins, failAt  int
	maps, mapFailAt int
	opened          []hwdec.Config
}

type fakeSurface struct{ f *fakeSlices }

func (fakeSurface) Size() (int, int) { return testWidth, testHeight }

func (s fakeSurface) Map(dst *hwdec.Image) error {
	if s.f.maps++; s.f.maps == s.f.mapFailAt {
		return hwdec.ErrDevice
	}

	*dst = hwdec.Image{Width: testWidth, Height: testHeight, Depth: 8, Layout: 420, StrideY: testWidth, StrideC: testWidth / 2,
		Y: make([]uint8, testWidth*testHeight), Cb: make([]uint8, testWidth*testHeight/4), Cr: make([]uint8, testWidth*testHeight/4)}

	return nil
}

func (fakeSurface) Release() {}

func (f *fakeSlices) NewSurface() (hwdec.Surface, error) { return fakeSurface{f}, nil }

func (f *fakeSlices) BeginH264(*hwdec.H264Picture) error {
	if f.begins++; f.begins == f.failAt {
		return hwdec.ErrDevice
	}

	return nil
}

func (f *fakeSlices) SliceH264(*hwdec.H264Slice) error   { return nil }
func (f *fakeSlices) BeginHEVC(*hwdec.HEVCPicture) error { return hwdec.ErrUnsupported }
func (f *fakeSlices) SliceHEVC(*hwdec.HEVCSlice) error   { return hwdec.ErrUnsupported }
func (f *fakeSlices) DecodeVP9(*hwdec.VP9Picture) error  { return hwdec.ErrUnsupported }
func (f *fakeSlices) DecodeAV1(*hwdec.AV1Picture) error  { return hwdec.ErrUnsupported }
func (f *fakeSlices) End() error                         { return nil }
func (f *fakeSlices) Reset() error                       { return nil }
func (f *fakeSlices) Close() error                       { return nil }

func TestHardwareFallback(t *testing.T) {
	units, want := testUnits(t)

	for i, failAt := range []int{1, 3, len(units), len(units) + 3, 1, 3, len(units) + 3} {
		fake := &fakeSlices{failAt: failAt}
		if i >= 4 {
			fake = &fakeSlices{mapFailAt: failAt}
		}

		saved := newSliceDecoder
		newSliceDecoder = func(c hwdec.Config) (hwdec.SliceDecoder, error) {
			fake.opened = append(fake.opened, c)

			return fake, nil
		}

		dec := &avcDecoder{d: &avc.Decoder{Threads: 1}, counts: new(h264Counts)}
		dec.accel = &accelerator{open: newSliceDecoder, all: map[hwdec.Config]hwdec.SliceDecoder{}}
		dec.d.Accel = dec.accel

		var buf []byte

		for i, unit := range append(units, units...) {
			if dec.accel != nil && i == len(units)+1 && len(dec.since) != 1 {
				t.Fatalf("fail at %d: %d units kept for replay", failAt, len(dec.since))
			}

			buf = append(buf[:0], unit...)

			pic, err := dec.Decode(buf)
			if err != nil || pic == nil {
				t.Fatalf("fail at %d, frame %d: %v, picture %v", failAt, i, err, pic != nil)
			}

			if i+1 >= failAt {
				if dec.accel != nil {
					t.Fatalf("fail at %d, frame %d: still on the hardware", failAt, i)
				}

				sameAsFFmpeg(t, i%len(units), pic, want)
			}
		}

		if got := dec.counts.hardware.Load(); got != int64(failAt-1) {
			t.Errorf("fail at %d: %d frames counted in hardware", failAt, got)
		}

		if len(fake.opened) != 1 || fake.opened[0].Width != testWidth || fake.opened[0].Height != testHeight {
			t.Errorf("fail at %d: opened %+v", failAt, fake.opened)
		}

		dec.Close()
		newSliceDecoder = saved
	}
}

func TestRDPKeyEvents(t *testing.T) {
	a, ctrl := rdpKeys['a'], rdpKeys[iup.K_LCTRL]

	for _, c := range []struct {
		key, press int
		mac        bool
		want       []keyEvent
	}{
		{'a', 1, true, []keyEvent{{scancode: a, down: true}}},
		{'a', 0, true, []keyEvent{{scancode: a, down: false}}},
		{iup.XKeySys('A'), 1, true, []keyEvent{{scancode: ctrl, down: true}, {scancode: a, down: true}, {scancode: a, down: false}, {scancode: ctrl, down: false}}},
		{iup.XKeySys('A'), 0, true, nil},
		{iup.XKeySys('A'), 1, false, []keyEvent{{scancode: a, down: true}}},
		{iup.K_KP_1, 1, false, []keyEvent{{scancode: scancode{0x4F, false}, down: true}}},
		{iup.K_KP_CR, 1, false, []keyEvent{{scancode: scancode{0x1C, true}, down: true}}},
		{iup.K_KP_DIV, 0, false, []keyEvent{{scancode: scancode{0x35, true}, down: false}}},
		{0x10FFFF, 1, true, nil},
	} {
		if got := rdpKeyEvents(c.key, c.press, c.mac, 0); !slices.Equal(got, c.want) {
			t.Errorf("key %#x press %d mac %v: %v, want %v", c.key, c.press, c.mac, got, c.want)
		}
	}
}

func TestVNCKeyEvents(t *testing.T) {
	for _, c := range []struct {
		key, press int
		mac        bool
		want       []vncEvent
	}{
		{'a', 1, true, []vncEvent{{'a', true}}},
		{iup.XKeySys('A'), 1, true, []vncEvent{{iup.K_LCTRL, true}, {'A', true}, {'A', false}, {iup.K_LCTRL, false}}},
		{iup.XKeySys('A'), 0, true, nil},
		{iup.XKeySys('A'), 1, false, []vncEvent{{'A', true}}},
		{iup.K_CR, 0, false, []vncEvent{{0xFF0D, false}}},
	} {
		if got := vncKeyEvents(c.key, c.press, c.mac); !slices.Equal(got, c.want) {
			t.Errorf("key %#x press %d mac %v: %v, want %v", c.key, c.press, c.mac, got, c.want)
		}
	}

	home := iup.XKeyCtrl(iup.XKeyAlt(iup.K_HOME))

	for _, c := range []struct {
		key, press int
		want       bool
	}{
		{home, 1, true}, {home, 0, false}, {iup.XKeyCtrl(iup.K_HOME), 1, false}, {iup.XKeyAlt(iup.K_HOME), 1, false},
		{iup.XKeyShift(home), 1, true}, {iup.XKeyCtrl(iup.XKeyAlt(iup.K_END)), 1, false},
	} {
		if got := leaveKey(c.key, c.press); got != c.want {
			t.Errorf("leave key %#x press %d: %v", c.key, c.press, got)
		}
	}
}

func TestSessionStatus(t *testing.T) {
	now := time.Unix(1_000_000, 0)

	s := &session{}
	if got := sessionStatus(s, now); got != "" {
		t.Errorf("new session: %q", got)
	}

	s.setPhase("connecting")
	s.dims.Store("80×24")

	if got := sessionStatus(s, now); got != "connecting, 80×24" {
		t.Errorf("connecting: %q", got)
	}

	s.phase.Store(phase{text: "reconnecting", retry: now.Add(7500 * time.Millisecond)})

	if got := sessionStatus(s, now); got != "reconnecting in 8 s, 80×24" {
		t.Errorf("retry: %q", got)
	}

	if got := sessionStatus(s, now.Add(9*time.Second)); got != "reconnecting, 80×24" {
		t.Errorf("retry due: %q", got)
	}

	s.since.Store(now.Add(-125 * time.Second).Unix())
	s.cluster = "web"
	s.alertSilence.Store(true)
	s.keyboard.Store(true)
	s.flags = func() []string { return []string{"logging"} }
	s.summary = func() string { return "1024×768, H.264" }

	if got := sessionStatus(s, now); got != "connected 2 min, 1024×768, H.264, 80×24, cluster web, keyboard grabbed, notify on silence, logging" {
		t.Errorf("connected: %q", got)
	}

	s.local = true

	if got := sessionStatus(s, now); !strings.HasPrefix(got, "running 2 min,") {
		t.Errorf("local: %q", got)
	}
}

func TestOpenSessions(t *testing.T) {
	saved := sessions
	defer func() { sessions = saved }()

	sessions = []*session{{page: true}, {local: true}, {}}

	if got := openSessions(); got != 2 {
		t.Errorf("open sessions: %d", got)
	}
}

func alive(pid int) bool {
	p, err := os.FindProcess(pid)

	return err == nil && p.Signal(syscall.Signal(0)) == nil
}

func TestRunBefore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}

	ctx := context.Background()

	out := &output{}
	stop, err := automation{before: "echo hi"}.runBefore(ctx, out)
	if err != nil || stop == nil || out.last() != "hi" {
		t.Fatalf("plain: %v, output %q", err, out.last())
	}

	stop()

	if _, err := (automation{before: "echo boom; exit 3"}).runBefore(ctx, &output{}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("failure: %v", err)
	}

	began := time.Now()
	if _, err := (automation{before: "sleep 5", wait: 300 * time.Millisecond}).runBefore(ctx, &output{}); err == nil || !strings.Contains(err.Error(), "did not finish") || time.Since(began) > 4*time.Second {
		t.Errorf("time limit: %v after %v", err, time.Since(began))
	}

	if _, err := (automation{before: "echo gone; exit 2", keep: true, wait: 3 * time.Second}).runBefore(ctx, &output{}); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("kept command that fails: %v", err)
	}

	pidFile := filepath.Join(t.TempDir(), "pid")
	out = &output{print: func(string) {}}

	stop, err = automation{before: "sleep 30 & echo $! > " + pidFile + "; echo up; wait", keep: true, wait: 300 * time.Millisecond}.runBefore(ctx, out)
	if err != nil {
		t.Fatalf("keep: %v", err)
	}

	if !out.quiet.Load() {
		t.Error("output still printed after connecting")
	}

	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}

	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	if pid <= 0 || !alive(pid) {
		t.Fatalf("background child %d not running", pid)
	}

	began = time.Now()
	stop()

	deadline := time.Now().Add(5 * time.Second)
	for alive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}

	if alive(pid) {
		t.Errorf("child %d still running after stop", pid)
	}

	if time.Since(began) > 4*time.Second {
		t.Errorf("stop took %v", time.Since(began))
	}

	cancelled, cancel := context.WithCancel(ctx)
	time.AfterFunc(200*time.Millisecond, cancel)

	if _, err := (automation{before: "sleep 5"}).runBefore(cancelled, &output{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestTypedLines(t *testing.T) {
	var got strings.Builder

	key := func(r rune) error {
		got.WriteRune(r)

		return nil
	}
	enter := func() error {
		got.WriteString("⏎")

		return nil
	}

	for in, want := range map[string]string{
		"dir\r":        "dir⏎",
		"a\r\nb\nc\rd": "a⏎b⏎c⏎d",
		"\r\n\r\n":     "⏎⏎",
		"čš":           "čš",
	} {
		got.Reset()

		if err := lines(in, key, enter); err != nil || got.String() != want {
			t.Errorf("%q: %q %v, want %q", in, got.String(), err, want)
		}
	}

	stop := errors.New("stop")
	if err := lines("ab", func(rune) error { return stop }, enter); !errors.Is(err, stop) {
		t.Errorf("error not returned: %v", err)
	}
}

func TestChangedNode(t *testing.T) {
	s := store.New(filepath.Join(t.TempDir(), "c.json"))
	group := &store.Node{Kind: store.Group, Name: "g", Settings: store.Settings{User: "team", Port: 2200}}
	n := &store.Node{Kind: store.Connection, Name: "box", Settings: store.Settings{Host: "10.0.0.1"}}

	if err := s.Add(s.Root, group); err != nil {
		t.Fatal(err)
	}

	if err := s.Add(group, n); err != nil {
		t.Fatal(err)
	}

	if changed(n, script.Change{}) != n {
		t.Error("no change made a copy")
	}

	c := changed(n, script.Change{Host: "10.9.9.9", Port: 2222})
	if r := c.Resolve(); c == n || r.Host != "10.9.9.9" || r.Port != 2222 || r.User != "team" {
		t.Errorf("changed: %+v", r)
	}

	if r := n.Resolve(); r.Host != "10.0.0.1" || r.Port != 2200 {
		t.Errorf("the stored connection changed: %+v", r)
	}

	if len(group.Children) != 1 {
		t.Errorf("the copy joined the tree: %d children", len(group.Children))
	}
}

func TestQuickProtocols(t *testing.T) {
	for _, c := range []struct {
		text, protocol, want, host, user string
		port                             int
	}{
		{"admin@box", "ssh", "ssh", "box", "admin", 0},
		{"admin@box:2222", "rdp", "rdp", "box", "admin", 2222},
		{"vnc://mac.lan", "ssh", "vnc", "mac.lan", "", 0},
		{"RDP://me@win:3390", "ssh", "rdp", "win", "me", 3390},
		{"telnet://[fe80::1]:23", "ssh", "telnet", "fe80::1", "", 23},
	} {
		n, err := quickNode(c.text, c.protocol)
		if err != nil || n.Protocol != c.want || n.Host != c.host || n.User != c.user || n.Port != c.port {
			t.Errorf("%q: %+v %v", c.text, n, err)
		}
	}

	for _, bad := range []string{"ftp://box", "://box", "ssh://", "box:99999"} {
		if _, err := quickNode(bad, "ssh"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestBellSamples(t *testing.T) {
	s := bellSamples()

	if want := int((bellTone + bellSilence).Seconds() * bellRate); len(s) != want {
		t.Fatalf("%d samples, want %d", len(s), want)
	}

	tone := int(bellTone.Seconds() * bellRate)
	peak := float32(0)

	for i, v := range s {
		if v > peak {
			peak = v
		}

		if i >= tone && v != 0 {
			t.Fatalf("sound in the silence at %d", i)
		}
	}

	if peak < 0.2 || peak > 0.25 || math.Abs(float64(s[0])) > 0.001 || math.Abs(float64(s[tone-1])) > 0.01 {
		t.Errorf("peak %v, first %v, last %v", peak, s[0], s[tone-1])
	}
}

func TestPhysicalKeys(t *testing.T) {
	a := scancode{0x1E, false}

	for _, c := range []struct {
		key, press, scan int
		mac              bool
		want             []keyEvent
	}{
		{'q', 1, 0x1E, false, []keyEvent{{scancode: a, down: true}}},
		{'a', 0, 0, false, []keyEvent{{scancode: a}}},
		{iup.K_RCTRL, 1, 0xE01D, false, []keyEvent{{scancode: scancode{0x1D, true}, down: true}}},
		{iup.K_LSUPER, 1, 0, false, []keyEvent{{scancode: scancode{0x5B, true}, down: true}}},
		{iup.K_LSUPER, 1, 0xE05B, false, []keyEvent{{scancode: scancode{0x5B, true}, down: true}}},
		{iup.K_PAUSE, 1, pauseScan, false, []keyEvent{{pause: true}}},
		{iup.K_PAUSE, 0, pauseScan, false, nil},
		{iup.K_PAUSE, 1, 0, false, []keyEvent{{pause: true}}},
		{iup.XKeyCtrl(iup.K_PAUSE), 1, pauseScan, false, []keyEvent{{scancode: scancode{0x46, true}, down: true}}},
		{iup.XKeySys('Q'), 1, 0x10, true, []keyEvent{{scancode: rdpKeys[iup.K_LCTRL], down: true}, {scancode: scancode{0x10, false}, down: true}, {scancode: scancode{0x10, false}}, {scancode: rdpKeys[iup.K_LCTRL]}}},
		{'x', 1, 0x1234, false, []keyEvent{{scancode: scancode{0x2D, false}, down: true}}},
		{'x', 1, 0x1E01D, false, []keyEvent{{scancode: scancode{0x2D, false}, down: true}}},
		{0x10FFFF, 1, 0, false, nil},
	} {
		if got := rdpKeyEvents(c.key, c.press, c.mac, c.scan); !slices.Equal(got, c.want) {
			t.Errorf("key %#x press %d scan %#x: %v, want %v", c.key, c.press, c.scan, got, c.want)
		}
	}
}

func TestDesktopEntry(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("freedesktop entries")
	}

	config := t.TempDir()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", config)

	exe, err := executable()
	if err != nil {
		t.Fatal(err)
	}

	if err := install(); err != nil {
		t.Fatal(err)
	}

	desktop, icon, _ := installPaths()
	theme := filepath.Dir(filepath.Dir(filepath.Dir(icon)))

	if filepath.Base(theme) != "hicolor" {
		t.Errorf("icon theme folder %s", theme)
	}

	old := time.Now().Add(-time.Hour)
	os.Chtimes(theme, old, old)

	if err := install(); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Stat(theme); err != nil || !info.ModTime().After(old.Add(time.Minute)) {
		t.Errorf("icon theme folder not touched: %v %v", info.ModTime(), err)
	}

	data, err := os.ReadFile(desktop)
	if err != nil || !strings.Contains(string(data), "\nExec="+execQuote(exe)+"\n") || strings.Contains(string(data), "\nExec=veza\n") {
		t.Errorf("desktop entry %q %v", data, err)
	}

	if svg, err := os.ReadFile(icon); err != nil || !bytes.Equal(svg, svgLogo) {
		t.Errorf("icon %v", err)
	}

	if autostartEnabled() {
		t.Error("autostart on before it was set")
	}

	if err := setAutostart(true); err != nil || !autostartEnabled() {
		t.Fatalf("autostart on: %v", err)
	}

	data, _ = os.ReadFile(filepath.Join(config, "autostart", appID+".desktop"))
	if !strings.Contains(string(data), "\nExec="+execQuote(exe)+" "+autostartFlag+"\n") || !strings.HasSuffix(string(data), "X-GNOME-Autostart-enabled=true\n") {
		t.Errorf("autostart entry %q", data)
	}

	if err := setAutostart(false); err != nil || autostartEnabled() {
		t.Errorf("autostart off: %v", err)
	}

	if err := setAutostart(false); err != nil {
		t.Errorf("autostart off twice: %v", err)
	}

	if err := uninstall(); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{desktop, icon} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left: %v", p, err)
		}
	}

	for in, want := range map[string]string{
		"/usr/bin/veza":         "/usr/bin/veza",
		"/opt/my apps/veza":     `"/opt/my apps/veza"`,
		`/tmp/a"b$c/veza`:       `"/tmp/a\"b\$c/veza"`,
		"/home/x/go/bin/veza":   "/home/x/go/bin/veza",
		"/tmp/back`tick/veza":   "\"/tmp/back\\`tick/veza\"",
		`C:\Program Files\veza`: `"C:\\Program Files\\veza"`,
	} {
		if got := execQuote(in); got != want {
			t.Errorf("quote %q: %q, want %q", in, got, want)
		}
	}
}

func TestProxyCommand(t *testing.T) {
	for _, c := range []struct{ command, want string }{
		{"ssh -W %h:%p gate", "ssh -W 10.0.0.5:2222 gate"},
		{"nc -X 5 -x proxy:1080 %h %p", "nc -X 5 -x proxy:1080 10.0.0.5 2222"},
		{"connect %r@%n 100%% %x %", "connect ops@box 100% %x %"},
		{"", ""},
	} {
		if got := proxyCommand(c.command, nil, "10.0.0.5", 2222, "ops", "box"); got != c.want {
			t.Errorf("%q: got %q, want %q", c.command, got, c.want)
		}
	}

	if got := proxyCommand("ssh -W %h:%p gate", &sshconn.Client{}, "h", 22, "u", "n"); got != "" {
		t.Errorf("through a jump host: %q", got)
	}
}

func TestAgo(t *testing.T) {
	now := time.Now()

	for _, c := range []struct {
		before time.Duration
		want   string
	}{
		{20 * time.Second, "just now"},
		{13*time.Minute + 59*time.Second, "13 min ago"},
		{3*time.Hour + 40*time.Minute, "3 h ago"},
		{47 * time.Hour, "47 h ago"},
	} {
		if got := ago(now.Add(-c.before)); got != c.want {
			t.Errorf("%v: got %q, want %q", c.before, got, c.want)
		}
	}

	old := now.Add(-72 * time.Hour)
	if got := ago(old); got != old.Format("2 Jan") {
		t.Errorf("72h: got %q", got)
	}
}

type fakeFile struct {
	name string
	size int64
	mode os.FileMode
	at   time.Time
}

func (f fakeFile) Name() string       { return f.name }
func (f fakeFile) Size() int64        { return f.size }
func (f fakeFile) Mode() os.FileMode  { return f.mode }
func (f fakeFile) ModTime() time.Time { return f.at }
func (f fakeFile) IsDir() bool        { return f.mode.IsDir() }
func (f fakeFile) Sys() any           { return nil }

func TestSortEntries(t *testing.T) {
	day := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	list := []os.FileInfo{
		fakeFile{"b.txt", 300, 0o644, day},
		fakeFile{"src", 0, os.ModeDir | 0o755, day.Add(time.Hour)},
		fakeFile{"A.log", 100, 0o600, day.Add(2 * time.Hour)},
		fakeFile{".cache", 0, os.ModeDir | 0o700, day},
		fakeFile{"c.bin", 100, 0o755, day.Add(-time.Hour)},
	}

	names := func() string {
		var out []string
		for _, e := range list {
			out = append(out, e.Name())
		}

		return strings.Join(out, " ")
	}

	for _, c := range []struct {
		col        int
		descending bool
		want       string
	}{
		{1, false, ".cache src A.log b.txt c.bin"},
		{1, true, "src .cache c.bin b.txt A.log"},
		{2, false, ".cache src A.log c.bin b.txt"},
		{2, true, ".cache src b.txt A.log c.bin"},
		{3, false, ".cache src c.bin b.txt A.log"},
		{4, false, ".cache src A.log b.txt c.bin"},
	} {
		sortEntries(list, c.col, c.descending)
		if got := names(); got != c.want {
			t.Errorf("column %d descending %v: %s, want %s", c.col, c.descending, got, c.want)
		}
	}

	file, folder := fakeFile{"notes", 2048, 0o640, day}, fakeFile{"etc", 4096, os.ModeDir | 0o755, day}
	for _, c := range []struct {
		e    os.FileInfo
		col  int
		want string
	}{
		{file, 1, "notes"}, {file, 2, "2.0 kB"}, {file, 3, "2026-12-04 10:00"}, {file, 4, "-rw-r-----"},
		{folder, 2, ""}, {folder, 4, "drwxr-xr-x"}, {file, 5, ""},
	} {
		if got := fileCell(c.e, c.col); got != c.want {
			t.Errorf("%s column %d: %q, want %q", c.e.Name(), c.col, got, c.want)
		}
	}

	if got := itemCount(3, 0); got != "3 items" {
		t.Errorf("count: %q", got)
	}

	if got := itemCount(3, 2); got != "3 items, 2 hidden" {
		t.Errorf("count with hidden: %q", got)
	}
}

func TestRoughly(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{40 * time.Second, ""},
		{2*time.Minute + 59*time.Second, "2 min"},
		{2*time.Hour + 5*time.Minute + 30*time.Second, "2 h 5 min"},
		{3*24*time.Hour + 4*time.Hour + 7*time.Minute, "3 days 4 h"},
	} {
		if got := roughly(c.d); got != c.want {
			t.Errorf("%v: %q, want %q", c.d, got, c.want)
		}
	}
}

func TestTransferText(t *testing.T) {
	for _, c := range []struct {
		name        string
		done, total int64
		spent       time.Duration
		want        string
	}{
		{"a.iso", 3 << 20, -1, time.Second, "a.iso, 3.0 MB"},
		{"a.iso", 0, 10 << 20, 0, "0%, 0 B of 10.0 MB"},
		{"a.iso", 5 << 20, 10 << 20, 500 * time.Millisecond, "50%, 5.0 MB of 10.0 MB"},
		{"a.iso", 5 << 20, 10 << 20, 5 * time.Second, "50%, 5.0 MB of 10.0 MB, 1.0 MB/s, 5 s left"},
		{"a.iso", 1 << 20, 100 << 20, 10 * time.Second, "1%, 1.0 MB of 100.0 MB, 102.4 kB/s, 16 min 30 s left"},
		{"a.iso", 12 << 20, 10 << 20, 4 * time.Second, "100%, 12.0 MB of 10.0 MB, 3.0 MB/s, 0 s left"},
	} {
		if got := transferText(c.name, c.done, c.total, c.spent); got != c.want {
			t.Errorf("%d of %d after %v: %q, want %q", c.done, c.total, c.spent, got, c.want)
		}
	}

	if got := countText("logs", 2, 5, 0); got != "logs, 2 of 5" {
		t.Errorf("count: %q", got)
	}
}

func TestReplaceQuestion(t *testing.T) {
	for _, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"a.txt"}, "a.txt is already there. Replace it?"},
		{[]string{"a", "b"}, "2 of these are already there: a, b. Replace them?"},
		{[]string{"a", "b", "c", "d", "e", "f", "g"}, "7 of these are already there: a, b, c, d, e and 2 more. Replace them?"},
	} {
		if got := replaceQuestion(c.names); got != c.want {
			t.Errorf("%v: %q", c.names, got)
		}
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/home/u":              `'/home/u'`,
		"/srv/my files":        `'/srv/my files'`,
		"/tmp/it's":            `'/tmp/it'\''s'`,
		"/x/$HOME/`id`; rm -r": `'/x/$HOME/` + "`id`" + `; rm -r'`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}

func TestTemplates(t *testing.T) {
	prompts := map[string][]string{
		"Arista: enable and no paging":             {"switch>", "switch#"},
		"Juniper: no paging":                       {"admin@router> "},
		"Huawei: no paging":                        {"<HUAWEI>"},
		"HPE Aruba: skip the banner and no paging": {"Press any key to continue", "switch# "},
		"MikroTik: decline the license question":   {"Do you want to see the software license? [Y/n]: "},
	}

	for _, tp := range templates {
		rules, err := store.ParseExpect(strings.Join(tp.rules, "\n"))
		if err != nil || len(rules) != len(tp.rules) {
			t.Errorf("%s: %v", tp.name, err)

			continue
		}

		outputs, ok := prompts[tp.name]
		if !ok {
			continue
		}

		m, _ := expect.New(rules)
		for i, out := range outputs {
			if sent := m.Feed([]byte(out)); len(sent) != 1 {
				t.Errorf("%s: prompt %d %q answered %q", tp.name, i+1, out, sent)
			}
		}

		if !m.Done() {
			t.Errorf("%s: rules left after the prompts", tp.name)
		}
	}
}

func TestListedShells(t *testing.T) {
	dir := t.TempDir()

	bash := filepath.Join(dir, "bash")
	if err := os.WriteFile(bash, nil, 0o755); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "bin-bash")
	if err := os.Symlink(bash, link); err != nil {
		t.Skip(err)
	}

	text := "# /etc/shells\n\n" + bash + "\n" + link + "\n/nonexistent/zsh\n  " + bash + "  \n"
	exists := func(path string) bool {
		_, err := os.Stat(path)

		return err == nil
	}

	if got := listedShells(text, exists); !slices.Equal(got, []string{bash}) {
		t.Errorf("listedShells = %q", got)
	}

	if got := quoteArg(`C:\Program Files\Git\bin\bash.exe`); got != `"C:\Program Files\Git\bin\bash.exe"` {
		t.Errorf("quoteArg = %s", got)
	}
}

func TestSchemeColors(t *testing.T) {
	s := prefs.Scheme{Text: "aaaaaa", Background: "111111"}

	for i := range schemeItems {
		*schemeColor(&s, i) = hexOf(0, 0, i+1)
	}

	seen := map[string]bool{s.Text: true, s.Background: true, s.Cursor: true, s.SelectedText: true, s.SelectedBackground: true}
	for _, c := range s.Colors {
		seen[c] = true
	}

	if len(seen) != len(schemeItems) {
		t.Errorf("%d items share fields: %+v", len(schemeItems)-len(seen), s)
	}

	plain := prefs.Scheme{Text: "aaaaaa", Background: "111111"}
	for item, want := range map[int]string{2: "aaaaaa", 3: "111111", 4: "aaaaaa"} {
		if got := shownColor(plain, item); got != want {
			t.Errorf("%s shows %s, want %s", schemeItems[item], got, want)
		}
	}

	if got := hexOf(255, 184, 108); got != "ffb86c" || rgb(got) != "255 184 108" {
		t.Errorf("hexOf = %s, rgb = %s", got, rgb(got))
	}

	if names := namesOf(allSchemes([]prefs.Scheme{{Name: "Mine"}})); names[len(names)-1] != "Mine" || !builtin(names[0]) || builtin("Mine") {
		t.Errorf("names = %q", names)
	}
}
