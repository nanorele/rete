//go:build linux && !nox11

package browser

import (
	"image"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestProcessTreeIncludesChildren(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip("cannot start a child process:", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	tree := processTree(os.Getpid())
	if !tree[os.Getpid()] {
		t.Fatal("the root process is missing from its own tree")
	}
	if !tree[cmd.Process.Pid] {
		t.Fatalf("child %d is missing from the tree of %d", cmd.Process.Pid, os.Getpid())
	}
	if tree[1] {
		t.Fatal("init must not be part of the tree")
	}
}

func TestCanHostNeedsAnX11Window(t *testing.T) {
	if canHost(EngineFirefox, NativeHost{}) {
		t.Fatal("a host without a window must not be embeddable")
	}
	if canHost(EngineChrome, NativeHost{Handle: 1, Run: func(f func()) { f() }}) {
		t.Fatal("Chromium is not embeddable on Linux yet")
	}
	if HostPending(NativeHost{}) {
		t.Fatal("a missing window handle must not hold a session back on Linux")
	}
}

func TestCanHostAWaylandWindow(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	run := func(f func()) { f() }
	if !canHost(EngineFirefox, NativeHost{Wayland: true, Run: run}) {
		t.Fatal("Firefox must be embeddable in a Wayland window")
	}
	if canHost(EngineFirefox, NativeHost{Wayland: true}) {
		t.Fatal("a Wayland host that cannot run on the window thread must not be embeddable")
	}
	if canHost(EngineChrome, NativeHost{Wayland: true, Run: run}) {
		t.Fatal("Chromium is not embeddable on Linux yet")
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if canHost(EngineFirefox, NativeHost{Wayland: true, Run: run}) {
		t.Fatal("a runtime directory open to other users must not hold the browser socket")
	}
}

func TestNestedViewLifecycle(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	released := 0
	host := NativeHost{Wayland: true, Run: func(f func()) { f() }, Parent: func() (string, func()) {
		return "wayland:handle", func() { released++ }
	}}
	v, err := newView(host, false)
	if err != nil {
		t.Fatal(err)
	}
	if !v.drawn() || v.Nested() == nil {
		t.Fatal("a Wayland host must get a drawn view")
	}
	env := strings.Join(v.env(), " ")
	for _, want := range []string{"WAYLAND_DISPLAY=" + v.Nested().Display(), "MOZ_ENABLE_WAYLAND=1", "GDK_BACKEND=wayland"} {
		if !strings.Contains(env, want) {
			t.Errorf("environment %q lacks %q", env, want)
		}
	}
	if v.Alive() || v.Ready() || v.Visible() {
		t.Error("a view without a browser window must not be alive")
	}
	NestedKeymap(1, []byte("xkb_keymap {};"))
	NestedModifiers(1, 0, 0, 0)
	if NestedKey(30, true) {
		t.Error("a key was taken by a view that has no focused page")
	}
	v.SetBounds(image.Rect(0, 0, 640, 480))
	v.SetVisible(true)
	v.Rest()
	v.Release()
	v.Release()
	if released != 1 {
		t.Errorf("the parent handle was released %d times, want 1", released)
	}
	if n := len(nestServers()); n != 0 {
		t.Errorf("%d nested servers left after Release", n)
	}
}

func TestSnapshotRowsAreReadInBothByteOrders(t *testing.T) {
	const width, height, stride = 3, 2, 16
	want := []byte{
		10, 20, 30, 255, 40, 50, 60, 255, 70, 80, 90, 255,
		1, 2, 3, 255, 0, 0, 0, 255, 250, 251, 252, 255,
	}
	for _, msb := range []bool{false, true} {
		src := make([]byte, stride*height)
		for i := range src {
			src[i] = 0xee
		}
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				r, g, b := want[(y*width+x)*4], want[(y*width+x)*4+1], want[(y*width+x)*4+2]
				px := src[y*stride+x*4:]
				if msb {
					px[0], px[1], px[2], px[3] = 0, r, g, b
				} else {
					px[0], px[1], px[2], px[3] = b, g, r, 0
				}
			}
		}
		out := make([]byte, width*height*4)
		if !packRows(src, stride, msb, width, height, out) {
			t.Fatalf("msb=%v: a picture with content was reported blank", msb)
		}
		for i := range want {
			if out[i] != want[i] {
				t.Fatalf("msb=%v: byte %d = %d, want %d (%v)", msb, i, out[i], want[i], out)
			}
		}
	}
	blank := make([]byte, stride*height)
	out := make([]byte, width*height*4)
	if packRows(blank, stride, false, width, height, out) {
		t.Fatal("an all-black picture was reported as having content")
	}
	if out[3] != 255 || out[len(out)-1] != 255 {
		t.Fatal("a blank picture was not made opaque")
	}
	if packRows(blank[:stride], stride, false, width, height, out) || packRows(blank, 8, false, width, height, out) || packRows(blank, stride, false, width, height, out[:8]) {
		t.Fatal("buffers that are too small were accepted")
	}
}

func BenchmarkSnapshotRows(b *testing.B) {
	const width, height = 1648, 927
	src := make([]byte, width*height*4)
	for i := range src {
		src[i] = byte(i)
	}
	out := make([]byte, width*height*4)
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		packRows(src, width*4, false, width, height, out)
	}
}

func TestXErrorsOnTheEmbeddingConnectionDoNotEndTheProcess(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("needs an X server")
	}
	if xserver() == nil {
		t.Skip("the X server is not reachable")
	}
	const missing = 0x7f0000a1
	if frameShown(missing) || frameSized(missing) || frameWidth(missing) != 0 {
		t.Fatal("a window that does not exist was reported as present")
	}
}
