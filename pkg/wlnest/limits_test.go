//go:build linux

package wlnest

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func memfd(t *testing.T, size int) int {
	t.Helper()
	fd, err := unix.MemfdCreate("wlnest-test", unix.MFD_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	return fd
}

func TestPoolSizeIsLimited(t *testing.T) {
	for _, size := range []int{-1, 0, maxPoolBytes + 4096} {
		s := startServer(t)
		c := dial(t, s)
		g := c.globals()
		c.send(g.shm, 0, c.id(), wlFD(memfd(t, 4096)), size)
		if !c.dropped(3 * time.Second) {
			t.Errorf("a pool of %d bytes was accepted", size)
		}
	}
}

func TestStrayFileDescriptorsAreLimited(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	fd := memfd(t, 16)
	for i := 0; i < maxPendingFDs+8; i++ {
		c.send(1, 0, c.id(), wlFD(fd))
	}
	c.mustDrop("file descriptors nobody asked for")
	s.mu.Lock()
	n := len(s.clients)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d clients left", n)
	}
}

func TestHostClipboardDoesNotOverrideAFreshCopy(t *testing.T) {
	s := startServer(t)
	s.SetClipboard("host text")
	hurry(s)
	c := dial(t, s)
	g := c.globals()
	dev, src := c.id(), c.id()
	c.send(g.data, 1, dev, g.seat)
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
	s.SetClipboard("host text")
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	if c.find(src, 2, 0) >= 0 {
		t.Fatal("a stale host clipboard cancelled a copy the page had just made")
	}
	s.mu.Lock()
	s.copiedAt = time.Now().Add(-2 * freshCopy)
	s.mu.Unlock()
	s.SetClipboard("another application")
	if !c.sync() || c.find(src, 2, 0) < 0 {
		t.Fatal("a later change of the host clipboard did not replace the page's copy")
	}
}
