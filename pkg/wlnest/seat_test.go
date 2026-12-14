//go:build linux

package wlnest

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type wlGlobals struct {
	registry, compositor, subcompositor, shm, output, seat, data, wm uint32
}

func TestTruncatedDescriptorsDropTheClient(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	fd := memfd(t, 16)
	args := []any{c.id()}
	for i := 0; i < 60; i++ {
		args = append(args, wlFD(fd))
	}
	c.send(1, 0, args...)
	c.mustDrop("a message with more descriptors than fit the control buffer")
}

func TestOldSeatGetsNoNewerPointerEvents(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := wlGlobals{registry: c.id()}
	c.send(1, 1, g.registry)
	g.compositor = c.bindAs(g.registry, 1, "wl_compositor", 4)
	g.shm = c.bindAs(g.registry, 3, "wl_shm", 1)
	g.seat = c.bindAs(g.registry, 5, "wl_seat", 1)
	g.wm = c.bindAs(g.registry, 7, "xdg_wm_base", 2)
	ptr := c.id()
	c.send(g.seat, 0, ptr)
	c.toplevel(g, 64, 64)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	s.PointerMotion(10, 10)
	s.PointerAxis(0, 10)
	if !c.sync() {
		t.Fatal("pointer events dropped the client")
	}
	if c.find(ptr, 0, 0) < 0 || c.find(ptr, 4, 0) < 0 {
		t.Fatal("the pointer got no enter or axis event")
	}
	if c.find(g.seat, 1, 0) >= 0 {
		t.Error("a version 1 seat got a name event")
	}
	if c.find(ptr, 5, 0) >= 0 {
		t.Error("a version 1 pointer got a frame event")
	}
	if c.find(ptr, 6, 0) >= 0 {
		t.Error("a version 1 pointer got an axis_source event")
	}
}

func keyEvents(c *wlClient, kbd uint32) (out [][2]uint32) {
	for _, e := range c.events {
		if e.obj == kbd && e.op == 3 && len(e.body) >= 16 {
			out = append(out, [2]uint32{order.Uint32(e.body[8:]), order.Uint32(e.body[12:])})
		}
	}
	return out
}

func focusedKeyboard(t *testing.T, s *Server) (*wlClient, uint32) {
	t.Helper()
	c := dial(t, s)
	g := c.globals()
	kbd := c.id()
	c.send(g.seat, 1, kbd)
	c.toplevel(g, 64, 64)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	return c, kbd
}

func TestKeysHeldWhenFocusLeavesAreReleased(t *testing.T) {
	for name, leave := range map[string]func(s *Server){
		"focus moved": func(s *Server) { s.KeyboardFocus(false) },
		"page hidden": func(s *Server) { s.SetVisible(false) },
	} {
		s := startServer(t)
		c, kbd := focusedKeyboard(t, s)
		s.KeyboardFocus(true)
		if !s.Key(30, true) || !s.Key(42, true) {
			t.Fatalf("%s: a key pressed in the page was not taken", name)
		}
		leave(s)
		if s.Key(30, false) {
			t.Errorf("%s: the release of a key was taken after the focus left", name)
		}
		if !c.sync() {
			t.Fatalf("%s: the client was dropped", name)
		}
		got := keyEvents(c, kbd)
		released := map[uint32]int{}
		for _, e := range got {
			if e[1] == 0 {
				released[e[0]]++
			}
		}
		if released[30] != 1 || released[42] != 1 {
			t.Errorf("%s: key events %v, want one release for each held key", name, got)
		}
	}
}

func TestReleaseOfAKeyPressedElsewhereIsNotTaken(t *testing.T) {
	s := startServer(t)
	c, kbd := focusedKeyboard(t, s)
	if s.Key(28, true) {
		t.Fatal("a key was taken while the page had no focus")
	}
	s.KeyboardFocus(true)
	if s.Key(28, false) {
		t.Error("the release of a key pressed outside the page was taken")
	}
	if !s.Key(31, true) || !s.Key(31, false) {
		t.Error("a key pressed and released in the page was not taken")
	}
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	if got := keyEvents(c, kbd); len(got) != 2 || got[0] != [2]uint32{31, 1} || got[1] != [2]uint32{31, 0} {
		t.Errorf("key events %v, want only the press and release of key 31", got)
	}
}

func offersSeen(c *wlClient, dev uint32) (n int) {
	for _, e := range c.events {
		if e.obj == dev && e.op == 5 {
			n++
		}
	}
	return n
}

func TestKeysAfterControlAreDeliveredAtOnce(t *testing.T) {
	s := startServer(t)
	c, kbd := focusedKeyboard(t, s)
	s.KeyboardFocus(true)
	s.Modifiers(controlMask, 0, 0, 0)
	if !s.Key(47, true) || !s.Key(47, false) {
		t.Fatal("a key pressed in the page was not taken")
	}
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	got := keyEvents(c, kbd)
	if len(got) != 2 || got[0] != [2]uint32{47, 1} || got[1] != [2]uint32{47, 0} {
		t.Fatalf("keys after Control arrived as %v, want them at once and in order", got)
	}
	if s.PasteExpected() {
		t.Fatal("pressing Control alone asked for the host clipboard")
	}
}

func TestModifierAndPointerPressRenewTheOffer(t *testing.T) {
	s := startServer(t)
	c, _, dev := pasteClient(t, s)
	renewed := func(act func()) bool {
		t.Helper()
		if !c.sync() {
			t.Fatal("the client was dropped")
		}
		before := offersSeen(c, dev)
		act()
		if !c.sync() {
			t.Fatal("the client was dropped")
		}
		return offersSeen(c, dev) > before
	}
	if renewed(func() { s.Modifiers(controlMask, 0, 0, 0) }) {
		t.Fatal("a modifier pressed while the page has no focus renewed the offer")
	}
	s.Modifiers(0, 0, 0, 0)
	if !renewed(func() { s.KeyboardFocus(true) }) {
		t.Fatal("giving the page the focus did not renew the offer")
	}
	if !renewed(func() { s.Modifiers(controlMask, 0, 0, 0) }) {
		t.Fatal("Control pressed in the focused page did not renew the offer")
	}
	if !renewed(func() { s.Modifiers(controlMask|shiftMask, 0, 0, 0) }) {
		t.Fatal("Shift pressed in the focused page did not renew the offer")
	}
	if renewed(func() { s.Modifiers(shiftMask, 0, 0, 0) }) || renewed(func() { s.Modifiers(0, 0, 0, 0) }) {
		t.Fatal("releasing a modifier renewed the offer")
	}
	s.PointerMotion(10, 10)
	if !renewed(func() { s.PointerButton(ButtonRight, true) }) {
		t.Fatal("a pointer press in the focused page did not renew the offer")
	}
	if renewed(func() { s.PointerButton(ButtonRight, false) }) {
		t.Fatal("a pointer release renewed the offer")
	}
	if s.PasteExpected() {
		t.Fatal("renewing the offer read the host clipboard")
	}
}

func TestPageThatOwnsTheSelectionIsCheckedAgainstTheHost(t *testing.T) {
	s := startServer(t)
	s.SetClipboard("host text")
	hurry(s)
	c := dial(t, s)
	g := c.globals()
	kbd, dev, src := c.id(), c.id(), c.id()
	c.send(g.seat, 1, kbd)
	c.send(g.data, 1, dev, g.seat)
	c.toplevel(g, 64, 64)
	c.send(g.data, 0, src)
	c.send(src, 0, "text/plain")
	c.send(dev, 1, src, uint32(1))
	if !c.waitEvent(src, 1, 3*time.Second) || len(c.fds) == 0 {
		t.Fatal("the source was not asked for its data")
	}
	w := c.fds[len(c.fds)-1]
	_, _ = unix.Write(w, []byte("page text"))
	_ = unix.Close(w)
	c.fds = c.fds[:len(c.fds)-1]
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		got := s.clipboard
		s.mu.Unlock()
		if got == "page text" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the copy did not arrive, clipboard is %q", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.KeyboardFocus(true)
	s.Modifiers(controlMask, 0, 0, 0)
	s.Modifiers(0, 0, 0, 0)
	if s.PasteExpected() {
		t.Fatal("a copy made a moment ago was checked against the host")
	}
	s.mu.Lock()
	s.copiedAt = time.Now().Add(-2 * freshCopy)
	s.mu.Unlock()
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	before := offersSeen(c, dev)
	s.Modifiers(controlMask, 0, 0, 0)
	if !s.PasteExpected() {
		t.Fatal("Control in a page that owns the selection did not check the host clipboard")
	}
	if !c.sync() || offersSeen(c, dev) != before {
		t.Fatal("the page was offered a selection while it owns one itself")
	}
	s.SetClipboard("page text")
	if !c.sync() || c.find(src, 2, 0) >= 0 {
		t.Fatal("the page lost its selection although the host still holds its copy")
	}
	s.SetClipboard("another application")
	if !c.sync() || c.find(src, 2, 0) < 0 {
		t.Fatal("a changed host clipboard did not replace the selection of the page")
	}
	if offersSeen(c, dev) <= before {
		t.Fatal("the page was not offered the host clipboard after losing its selection")
	}
}

func TestSmoothScrollIsSentAsAFingerAndStopped(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	ptr := c.id()
	c.send(g.seat, 0, ptr)
	c.toplevel(g, 64, 64)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	s.PointerMotion(10, 10)
	s.PointerAxis(0, 10)
	s.PointerScroll(0, 20)
	s.PointerScroll(0, 0)
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	var sources []uint32
	var values []int32
	for _, e := range c.events {
		if e.obj != ptr {
			continue
		}
		switch e.op {
		case 6:
			sources = append(sources, order.Uint32(e.body))
		case 4:
			values = append(values, int32(order.Uint32(e.body[8:]))/256)
		}
	}
	if len(sources) != 2 || sources[0] != 0 || sources[1] != 1 {
		t.Fatalf("axis sources %v, want a wheel and then a finger", sources)
	}
	if len(values) != 2 || values[0] != 10 || values[1] != 20 {
		t.Fatalf("axis values %v, want 10 and 20", values)
	}
	if c.find(ptr, 7, 0) >= 0 {
		t.Fatal("the scroll was stopped while the finger may still be moving")
	}
	if !c.waitEvent(ptr, 7, 3*time.Second) {
		t.Fatal("a smooth scroll was never stopped")
	}
}
