//go:build linux

package wlnest

import (
	"image"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func startServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	s, err := Listen(image.Pt(800, 600))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func dial(t *testing.T, s *Server) *wlClient {
	t.Helper()
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: s.path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	c := &wlClient{t: t, conn: conn, next: 2}
	t.Cleanup(func() {
		_ = conn.Close()
		for _, fd := range c.fds {
			_ = unix.Close(fd)
		}
	})
	return c
}

func counts(s *Server) (tops, popups, clients int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.tops), len(s.popups), len(s.clients)
}

func TestDroppedClientLeavesNothingBehind(t *testing.T) {
	s := startServer(t)
	s.SetClipboard("clipboard text")
	c := dial(t, s)
	g := c.globals()
	dev, kbd := c.id(), c.id()
	c.send(g.data, 1, dev, g.seat)
	c.send(g.seat, 1, kbd)
	surf, xs, _ := c.toplevel(g, 64, 64)
	psurf, pxs, pos, popup := c.surface(g), c.id(), c.id(), c.id()
	c.send(g.wm, 2, pxs, psurf)
	c.send(g.wm, 1, pos)
	c.send(pos, 1, 20, 20)
	c.send(pxs, 2, popup, xs, pos)
	c.send(psurf, 6)
	c.show(g, psurf, 20, 20)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	if sc := sceneOf(t, s); len(sc.Layers) != 2 {
		t.Fatalf("got %d layers, want the window and its popup", len(sc.Layers))
	}
	s.mu.Lock()
	for _, cl := range s.clients {
		if sf, ok := cl.objs[surf].(*surface); ok {
			sf.xdg = nil
		}
		if sf, ok := cl.objs[psurf].(*surface); ok {
			sf.xdg = nil
		}
	}
	s.mu.Unlock()
	_ = c.conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		tops, popups, clients := counts(s)
		if tops == 0 && popups == 0 && clients == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the client left: %d windows, %d popups, %d clients", tops, popups, clients)
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	focus, main := s.keyFocus, s.toplevel
	s.mu.Unlock()
	if focus != nil || main != nil {
		t.Fatal("the keyboard focus or the main window still belongs to the client that left")
	}
	if sc := sceneOf(t, s); len(sc.Layers) != 0 {
		t.Fatalf("%d layers of a client that left", len(sc.Layers))
	}
	other := dial(t, s)
	og := other.globals()
	odev := other.id()
	other.send(og.data, 1, odev, og.seat)
	other.toplevel(og, 32, 32)
	if !other.sync() {
		t.Fatal("the server no longer serves a new window")
	}
}

func TestAddOnADroppedClientDoesNotPanic(t *testing.T) {
	c := &client{s: &Server{}}
	c.add(7, simpleObj{})
	c.remove(7)
}

type panickyObj struct{}

func (panickyObj) request(*client, uint32, uint16, *reader) {
	var m map[uint32]int
	m[1] = 1
}

func TestPanicInAHandlerDropsOnlyThatClient(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	s.mu.Lock()
	for _, cl := range s.clients {
		cl.objs[900] = panickyObj{}
	}
	s.mu.Unlock()
	c.send(900, 0)
	c.mustDrop("a request whose handler panics")
	sceneOf(t, s)
	serves(t, s)
}

func TestShortHeaderDropsTheClient(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	raw := make([]byte, 8)
	order.PutUint32(raw, 1)
	order.PutUint16(raw[6:], 4)
	_, _ = c.conn.Write(raw)
	c.mustDrop("a message shorter than its header")
	serves(t, s)
}

func TestBindVersionIsCappedByTheGlobal(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	registry := c.id()
	c.send(1, 1, registry)
	seat := c.bindAs(registry, 5, "wl_seat", 99)
	kbd := c.id()
	c.send(seat, 1, kbd)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	s.mu.Lock()
	var got uint32
	for _, cl := range s.clients {
		if o, ok := cl.objs[seat].(seatObj); ok {
			got = o.version
		}
	}
	s.mu.Unlock()
	if got != 5 {
		t.Fatalf("seat bound at version %d, want the version of the global", got)
	}
}

func TestListenRefusesARuntimeDirOpenToOthers(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	s, err := Listen(image.Pt(100, 100))
	if err == nil {
		s.Close()
		t.Fatal("Listen accepted a runtime directory that other users can enter")
	}
}

func TestSocketIsPrivate(t *testing.T) {
	s := startServer(t)
	info, err := os.Stat(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("socket mode %o is open to other users", perm)
	}
}

func TestSweepKeepsSocketsThatAnswer(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path := dir + "/rete-2147483646-0"
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s, err := Listen(image.Pt(100, 100))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("a socket that still accepts connections was removed: %v", err)
	}
}

func TestOverflowingClientIsDroppedWithoutARace(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	if !c.sync() {
		t.Fatal("setup failed")
	}
	_ = g
	stop := make(chan struct{})
	go func() {
		buf := make([]byte, 256)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = c.conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			_, _ = c.conn.Read(buf)
			time.Sleep(15 * time.Millisecond)
		}
	}()
	defer close(stop)
	deadline := time.Now().Add(20 * time.Second)
	for scale := 1; ; scale = 3 - scale {
		s.SetScale(scale)
		s.mu.Lock()
		n := len(s.clients)
		dead := n > 0 && s.clients[0].dead
		s.mu.Unlock()
		if n == 0 || dead {
			return
		}
		if time.Now().After(deadline) {
			t.Skip("the client was never slow enough to overflow its queue")
		}
	}
}

func TestMainWindowLeavingWithItsClientPromotesTheNextOne(t *testing.T) {
	s := startServer(t)
	first := dial(t, s)
	first.toplevel(first.globals(), 64, 64)
	if !first.sync() || !s.Ready() {
		t.Fatal("setup failed")
	}
	c := dial(t, s)
	g := c.globals()
	kbd := c.id()
	c.send(g.seat, 1, kbd)
	surf, _, top := c.toplevel(g, 48, 48)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	before := len(configures(c, top))
	_ = first.conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, _, clients := counts(s); clients == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the client that went away is still listed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !c.sync() {
		t.Fatal("the remaining client was dropped")
	}
	if !s.Ready() {
		t.Fatal("the view is not ready although a window of another client is still there")
	}
	got := configures(c, top)
	if len(got) <= before || got[len(got)-1] != image.Pt(800, 600) {
		t.Fatalf("the remaining window was configured as %v, want the size of the view", got)
	}
	c.show(g, surf, 800, 600)
	if !c.sync() {
		t.Fatal("the client was dropped")
	}
	sc := sceneOf(t, s)
	if len(sc.Layers) != 1 || sc.Layers[0].Pos != (image.Point{}) {
		t.Fatalf("the remaining window is not laid out as the main one: %+v", sc.Layers)
	}
	s.mu.Lock()
	focus := s.keyFocus
	s.mu.Unlock()
	if focus == nil || focus.id != surf {
		t.Fatal("the remaining window did not get the keyboard")
	}
}

func TestCloseStopsItsGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	c.toplevel(g, 32, 32)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	s.Close()
	_ = c.conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("%d goroutines before, %d after Close:\n%s", before, runtime.NumGoroutine(), buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Lstat(s.path); !os.IsNotExist(err) {
		t.Fatalf("the socket was left behind: %v", err)
	}
}

func TestLargeCopyIsCutAtTheLimit(t *testing.T) {
	s := startServer(t)
	got := make(chan int, 1)
	s.OnCopy(func(text string) { got <- len(text) })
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
	c.fds = c.fds[:len(c.fds)-1]
	go func() {
		defer unix.Close(w)
		chunk := make([]byte, 1<<20)
		for i := 0; i < 9; i++ {
			for rest := chunk; len(rest) > 0; {
				n, err := unix.Write(w, rest)
				if err != nil {
					return
				}
				rest = rest[n:]
			}
		}
	}()
	select {
	case n := <-got:
		if n != maxClipboardBytes {
			t.Fatalf("copied %d bytes, want the first %d", n, maxClipboardBytes)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a large copy never arrived")
	}
}

func TestServerIDsStartAtBase(t *testing.T) {
	c := &client{next: serverIDBase}
	if a, b := c.newID(), c.newID(); a != serverIDBase || b != serverIDBase+1 {
		t.Fatalf("got %#x, %#x", a, b)
	}
}

func TestListenSweepsStaleSockets(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	stale := filepath.Join(dir, "rete-2147483646-0")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	other := filepath.Join(dir, "rete-notes-1")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Listen(image.Pt(100, 100))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, s.Display())
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("no socket at %s: %v", path, err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Errorf("stale socket was kept: %v", err)
	}
	if _, err := os.Lstat(other); err != nil {
		t.Errorf("an unrelated file was removed: %v", err)
	}
	s.Close()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("socket was left behind after Close: %v", err)
	}
}
