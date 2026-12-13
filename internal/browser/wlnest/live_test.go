//go:build linux

package wlnest

import (
	"image"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func compose(sc Scene, size image.Point) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: size})
	put := func(l Layer) {
		src := image.Image(l.Img)
		if l.Scale != 1 && l.Scale > 0 {
			b := l.Img.Bounds()
			scaled := image.NewRGBA(image.Rect(0, 0, int(float32(b.Dx())*l.Scale), int(float32(b.Dy())*l.Scale)))
			for y := 0; y < scaled.Rect.Dy(); y++ {
				for x := 0; x < scaled.Rect.Dx(); x++ {
					scaled.SetRGBA(x, y, l.Img.RGBAAt(int(float32(x)/l.Scale), int(float32(y)/l.Scale)))
				}
			}
			src = scaled
		}
		draw.Draw(out, src.Bounds().Add(l.Pos), src, image.Point{}, draw.Over)
	}
	for _, l := range sc.Layers {
		put(l)
	}
	if c := sc.Cursor; c != nil {
		put(*c)
	}
	return out
}

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestLiveClient(t *testing.T) {
	cmdline := os.Getenv("WLNEST_LIVE_CMD")
	out := os.Getenv("WLNEST_LIVE_OUT")
	if cmdline == "" || out == "" {
		t.Skip("set WLNEST_LIVE_CMD and WLNEST_LIVE_OUT to run a client against the nested compositor")
	}
	Logf = t.Logf
	size := image.Pt(900, 600)
	s, err := Listen(size)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	scale := 1
	if os.Getenv("WLNEST_LIVE_SCALE") == "2" {
		scale = 2
		s.SetScale(scale)
	}
	args := strings.Fields(cmdline)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "WAYLAND_DISPLAY="+s.Display(), "GDK_BACKEND=wayland", "MOZ_ENABLE_WAYLAND=1", "DISPLAY=")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	deadline := time.Now().Add(25 * time.Second)
	for !s.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("the client did not map a window")
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	sc := s.Scene()
	t.Logf("title %q, %d layers", s.Title(), len(sc.Layers))
	for _, l := range sc.Layers {
		t.Logf("layer at %v size %v scale %v", l.Pos, l.Img.Bounds().Size(), l.Scale)
	}
	savePNG(t, out+"-1.png", compose(sc, size))

	if path := os.Getenv("WLNEST_LIVE_KEYMAP"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s.Keymap(1, data)
		time.Sleep(300 * time.Millisecond)
		t.Logf("keymap sent, ready %v", s.Ready())
		s.Modifiers(4, 0, 0, 0)
		time.Sleep(300 * time.Millisecond)
		t.Logf("modifiers sent, ready %v", s.Ready())
		s.Modifiers(0, 0, 0, 0)
		s.KeyboardFocus(true)
		time.Sleep(300 * time.Millisecond)
		t.Logf("focused, ready %v", s.Ready())
		s.SetClipboard("from host")
		time.Sleep(300 * time.Millisecond)
		t.Logf("clipboard offered, ready %v", s.Ready())
		for _, code := range []uint32{30, 31, 32} {
			s.Key(code, true)
			s.Key(code, false)
		}
		time.Sleep(500 * time.Millisecond)
		t.Logf("keys sent, ready %v", s.Ready())
	}
	if os.Getenv("WLNEST_LIVE_HOVER") != "" {
		gens := func(sc Scene) (total uint64) {
			for _, l := range sc.Layers {
				total += l.Gen
			}
			return total
		}
		before := s.Scene()
		for i := 0; i < 100; i++ {
			s.PointerMotion(float64(300+i*4), float64(300+i%7))
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		after := s.Scene()
		t.Logf("100 motions over blank page: %d notifications, %d new buffers", after.Gen-before.Gen, gens(after)-gens(before))
		before = after
		for i := 0; i < 100; i++ {
			s.PointerMotion(float64(20+i*8), float64(30+i%7))
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		after = s.Scene()
		t.Logf("100 motions over controls: %d notifications, %d new buffers", after.Gen-before.Gen, gens(after)-gens(before))
		before = after
		time.Sleep(2 * time.Second)
		after = s.Scene()
		t.Logf("2 idle seconds: %d notifications, %d new buffers", after.Gen-before.Gen, gens(after)-gens(before))
	}
	s.KeyboardFocus(true)
	s.PointerMotion(float64(130*scale), float64(60*scale))
	time.Sleep(300 * time.Millisecond)
	s.PointerButton(ButtonRight, true)
	s.PointerButton(ButtonRight, false)
	time.Sleep(1200 * time.Millisecond)
	sc = s.Scene()
	t.Logf("after right click: %d layers, cursor %v", len(sc.Layers), sc.Cursor != nil)
	savePNG(t, out+"-2.png", compose(sc, size))
	s.Resize(image.Pt(700, 500))
	time.Sleep(1200 * time.Millisecond)
	s.DismissPopups()
	time.Sleep(500 * time.Millisecond)
	sc = s.Scene()
	for _, l := range sc.Layers {
		t.Logf("after resize: layer at %v size %v", l.Pos, l.Img.Bounds().Size())
	}
	savePNG(t, out+"-3.png", compose(sc, image.Pt(700, 500)))
}
