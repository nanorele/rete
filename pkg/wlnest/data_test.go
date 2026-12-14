//go:build linux

package wlnest

import (
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type wlFD int

const hurried = 300 * time.Millisecond

func hurry(s *Server) {
	s.mu.Lock()
	s.patience = hurried
	s.mu.Unlock()
}

func TestOfferToAReaderThatDoesNotReadIsGivenUpOn(t *testing.T) {
	s := startServer(t)
	hurry(s)
	text := string(make([]byte, 4<<20))
	c := dial(t, s)
	g := c.globals()
	dev := c.id()
	c.send(g.data, 1, dev, g.seat)
	c.toplevel(g, 32, 32)
	if !c.waitEvent(dev, 5, 3*time.Second) {
		t.Fatal("no selection was offered")
	}
	s.KeyboardFocus(true)
	i := c.find(dev, 0, 0)
	if i < 0 {
		t.Fatal("no data offer was introduced")
	}
	offer := order.Uint32(c.events[i].body)
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	c.send(offer, 1, "text/plain", wlFD(p[1]))
	if !c.sync() {
		t.Fatal("the offer request dropped the client")
	}
	_ = unix.Close(p[1])
	s.SetClipboard(text)
	time.Sleep(4 * hurried)
	total := 0
	buf := make([]byte, 1<<20)
	for {
		n, err := unix.Read(p[0], buf)
		if n <= 0 || err != nil {
			break
		}
		total += n
	}
	if total >= len(text) {
		t.Fatalf("the server kept writing %d bytes to a reader that was not reading", total)
	}
}

func pasteClient(t *testing.T, s *Server) (c *wlClient, kbd, dev uint32) {
	t.Helper()
	c = dial(t, s)
	g := c.globals()
	kbd, dev = c.id(), c.id()
	c.send(g.seat, 1, kbd)
	c.send(g.data, 1, dev, g.seat)
	c.toplevel(g, 64, 64)
	if !c.waitEvent(dev, 5, 3*time.Second) {
		t.Fatal("no selection was offered to the focused window")
	}
	return c, kbd, dev
}

func lastOffer(t *testing.T, c *wlClient, dev uint32) uint32 {
	t.Helper()
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	id := uint32(0)
	for _, e := range c.events {
		if e.obj == dev && e.op == 5 && len(e.body) >= 4 {
			id = order.Uint32(e.body)
		}
	}
	if id == 0 {
		t.Fatal("the last selection carries no offer")
	}
	return id
}

func askPaste(t *testing.T, c *wlClient, offer uint32) int {
	t.Helper()
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	c.send(offer, 1, "text/plain;charset=utf-8", wlFD(p[1]))
	if !c.sync() {
		t.Fatal("asking for the selection dropped the client")
	}
	_ = unix.Close(p[1])
	t.Cleanup(func() { _ = unix.Close(p[0]) })
	return p[0]
}

func pasted(t *testing.T, fd int, within time.Duration) (string, bool) {
	t.Helper()
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	var got []byte
	buf := make([]byte, 64<<10)
	deadline := time.Now().Add(within)
	for {
		n, err := unix.Read(fd, buf)
		switch {
		case n > 0:
			got = append(got, buf[:n]...)
		case n == 0 && err == nil:
			return string(got), true
		case err != unix.EAGAIN && err != unix.EINTR:
			t.Fatalf("read: %v", err)
		case time.Now().After(deadline):
			return string(got), false
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func TestPasteIsAnsweredWithTheHostClipboardOfThatMoment(t *testing.T) {
	s := startServer(t)
	var woken atomic.Int64
	s.OnDirty(func() { woken.Add(1) })
	c, _, dev := pasteClient(t, s)
	s.KeyboardFocus(true)
	if s.PasteExpected() {
		t.Fatal("the host clipboard was asked for before anything was pasted")
	}
	for _, text := range []string{"first", "second, after the host clipboard changed", ""} {
		before := woken.Load()
		fd := askPaste(t, c, lastOffer(t, c, dev))
		if !s.PasteExpected() {
			t.Fatal("a paste did not ask for the host clipboard")
		}
		if woken.Load() == before {
			t.Fatal("the interface was not woken up for the paste")
		}
		if s.PasteExpected() {
			t.Fatal("the request was not taken")
		}
		s.SetClipboard(text)
		got, done := pasted(t, fd, 3*time.Second)
		if !done || got != text {
			t.Fatalf("pasted %q (finished %v), want %q", got, done, text)
		}
	}
}

func TestSeveralRequestsOfOnePasteAreAnsweredTogether(t *testing.T) {
	s := startServer(t)
	c, _, dev := pasteClient(t, s)
	s.KeyboardFocus(true)
	offer := lastOffer(t, c, dev)
	a, b := askPaste(t, c, offer), askPaste(t, c, offer)
	if !s.PasteExpected() || s.PasteExpected() {
		t.Fatal("two requests of one paste did not ask the host exactly once")
	}
	s.SetClipboard("shared")
	for _, fd := range []int{a, b} {
		if got, done := pasted(t, fd, 3*time.Second); !done || got != "shared" {
			t.Fatalf("pasted %q (finished %v), want the host text in both", got, done)
		}
	}
}

func TestPasteThatTheHostNeverAnswersEndsEmpty(t *testing.T) {
	s := startServer(t)
	hurry(s)
	c, _, dev := pasteClient(t, s)
	s.KeyboardFocus(true)
	fd := askPaste(t, c, lastOffer(t, c, dev))
	began := time.Now()
	got, done := pasted(t, fd, 10*hurried)
	if !done || got != "" {
		t.Fatalf("pasted %q (finished %v), want an empty transfer that ends", got, done)
	}
	if took := time.Since(began); took > 6*hurried {
		t.Fatalf("the transfer was closed only after %v", took)
	}
	s.SetClipboard("late")
	fd = askPaste(t, c, lastOffer(t, c, dev))
	if !s.PasteExpected() {
		t.Fatal("a paste after an abandoned one did not ask for the host clipboard")
	}
	s.SetClipboard("next")
	if got, done := pasted(t, fd, 3*time.Second); !done || got != "next" {
		t.Fatalf("pasted %q (finished %v) after an abandoned paste", got, done)
	}
}

func TestNonTextPasteIsAnsweredEmpty(t *testing.T) {
	s := startServer(t)
	c, _, dev := pasteClient(t, s)
	s.KeyboardFocus(true)
	offer := lastOffer(t, c, dev)
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	c.send(offer, 1, "image/png", wlFD(p[1]))
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	_ = unix.Close(p[1])
	if got, done := pasted(t, p[0], 3*time.Second); !done || got != "" {
		t.Fatalf("an image request got %q (finished %v)", got, done)
	}
	if s.PasteExpected() {
		t.Fatal("an image request made the host clipboard be read")
	}
}
