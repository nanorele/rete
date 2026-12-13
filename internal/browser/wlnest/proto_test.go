//go:build linux

package wlnest

import (
	"image"
	"net"
	"os"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	debug.SetMaxStack(32 << 20)
	os.Exit(m.Run())
}

type wireEvent struct {
	obj  uint32
	op   uint16
	body []byte
}

type wlFD int

type wlClient struct {
	t      *testing.T
	conn   *net.UnixConn
	next   uint32
	in     []byte
	events []wireEvent
	fds    []int
	eof    bool
}

type wlGlobals struct {
	registry, compositor, subcompositor, shm, output, seat, data, wm uint32
}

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

func (c *wlClient) id() uint32 {
	id := c.next
	c.next++
	return id
}

func (c *wlClient) send(obj uint32, op uint16, args ...any) {
	buf := make([]byte, 8)
	var fds []int
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			buf = order.AppendUint32(buf, v)
		case int:
			buf = order.AppendUint32(buf, uint32(int32(v)))
		case string:
			buf = order.AppendUint32(buf, uint32(len(v)+1))
			buf = append(buf, v...)
			buf = append(buf, 0)
			for len(buf)%4 != 0 {
				buf = append(buf, 0)
			}
		case wlFD:
			fds = append(fds, int(v))
		default:
			c.t.Fatalf("unsupported argument %T", a)
		}
	}
	order.PutUint32(buf, obj)
	order.PutUint16(buf[4:], op)
	order.PutUint16(buf[6:], uint16(len(buf)))
	var oob []byte
	if len(fds) > 0 {
		oob = unix.UnixRights(fds...)
	}
	_, _, _ = c.conn.WriteMsgUnix(buf, oob, nil)
}

func (c *wlClient) read(deadline time.Time) bool {
	if c.eof {
		return false
	}
	buf := make([]byte, 64<<10)
	oob := make([]byte, unix.CmsgSpace(4*28))
	_ = c.conn.SetReadDeadline(deadline)
	n, oobn, _, _, err := c.conn.ReadMsgUnix(buf, oob)
	if oobn > 0 {
		if msgs, perr := unix.ParseSocketControlMessage(oob[:oobn]); perr == nil {
			for _, m := range msgs {
				if got, rerr := unix.ParseUnixRights(&m); rerr == nil {
					c.fds = append(c.fds, got...)
				}
			}
		}
	}
	if err != nil || n == 0 {
		if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
			c.eof = true
		}
		return false
	}
	c.in = append(c.in, buf[:n]...)
	for len(c.in) >= 8 {
		size := int(order.Uint16(c.in[6:]))
		if size < 8 || len(c.in) < size {
			break
		}
		c.events = append(c.events, wireEvent{obj: order.Uint32(c.in), op: order.Uint16(c.in[4:]), body: append([]byte(nil), c.in[8:size]...)})
		c.in = c.in[size:]
	}
	return true
}

func (c *wlClient) find(obj uint32, op uint16, from int) int {
	for i := from; i < len(c.events); i++ {
		if c.events[i].obj == obj && c.events[i].op == op {
			return i
		}
	}
	return -1
}

func (c *wlClient) waitEvent(obj uint32, op uint16, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	from := 0
	for {
		if i := c.find(obj, op, from); i >= 0 {
			return true
		}
		from = len(c.events)
		if !c.read(deadline) {
			return c.find(obj, op, from) >= 0
		}
	}
}

func (c *wlClient) sync() bool {
	id := c.id()
	c.send(1, 0, id)
	return c.waitEvent(id, 0, 3*time.Second)
}

func (c *wlClient) dropped(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for !c.eof {
		if !c.read(deadline) && !c.eof {
			return false
		}
	}
	return true
}

func (c *wlClient) mustDrop(what string) {
	c.t.Helper()
	if !c.dropped(3 * time.Second) {
		c.t.Fatalf("%s: the client was not disconnected", what)
	}
}

func (c *wlClient) bindAs(registry, name uint32, iface string, version uint32) uint32 {
	id := c.id()
	c.send(registry, 0, name, iface, version, id)
	return id
}

func (c *wlClient) globals() wlGlobals {
	g := wlGlobals{registry: c.id()}
	c.send(1, 1, g.registry)
	g.compositor = c.bindAs(g.registry, 1, "wl_compositor", 4)
	g.subcompositor = c.bindAs(g.registry, 2, "wl_subcompositor", 1)
	g.shm = c.bindAs(g.registry, 3, "wl_shm", 1)
	g.output = c.bindAs(g.registry, 4, "wl_output", 2)
	g.seat = c.bindAs(g.registry, 5, "wl_seat", 5)
	g.data = c.bindAs(g.registry, 6, "wl_data_device_manager", 3)
	g.wm = c.bindAs(g.registry, 7, "xdg_wm_base", 2)
	return g
}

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

func (c *wlClient) buffer(g wlGlobals, w, h int) uint32 {
	size := w * h * 4
	pool, buf := c.id(), c.id()
	c.send(g.shm, 0, pool, wlFD(memfd(c.t, size)), size)
	c.send(pool, 0, buf, 0, w, h, w*4, uint32(1))
	return buf
}

func (c *wlClient) surface(g wlGlobals) uint32 {
	id := c.id()
	c.send(g.compositor, 0, id)
	return id
}

func (c *wlClient) show(g wlGlobals, surf uint32, w, h int) {
	c.send(surf, 1, c.buffer(g, w, h), 0, 0)
	c.send(surf, 6)
}

func (c *wlClient) toplevel(g wlGlobals, w, h int) (surf, xs, top uint32) {
	surf, xs, top = c.surface(g), c.id(), c.id()
	c.send(g.wm, 2, xs, surf)
	c.send(xs, 1, top)
	c.send(surf, 6)
	c.show(g, surf, w, h)
	return surf, xs, top
}

func sceneOf(t *testing.T, s *Server) Scene {
	t.Helper()
	done := make(chan Scene, 1)
	go func() { done <- s.Scene() }()
	select {
	case sc := <-done:
		return sc
	case <-time.After(3 * time.Second):
		t.Fatal("Scene did not return: the server is stuck")
		return Scene{}
	}
}

func serves(t *testing.T, s *Server) {
	t.Helper()
	c := dial(t, s)
	if !c.sync() {
		t.Fatal("the server no longer answers a new client")
	}
}

const hurried = 300 * time.Millisecond

func hurry(s *Server) {
	s.mu.Lock()
	s.patience = hurried
	s.mu.Unlock()
}

func counts(s *Server) (tops, popups, clients int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.tops), len(s.popups), len(s.clients)
}

func TestPopupWithItselfAsParentIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, xs, pos, popup := c.surface(g), c.id(), c.id(), c.id()
	c.send(g.wm, 2, xs, surf)
	c.send(g.wm, 1, pos)
	c.send(pos, 1, 100, 50)
	c.send(xs, 2, popup, xs, pos)
	c.mustDrop("a popup that is its own parent")
	sceneOf(t, s)
	serves(t, s)
}

func TestPopupParentCycleIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	sa, sb, xa, xb, pos, pa, pb := c.surface(g), c.surface(g), c.id(), c.id(), c.id(), c.id(), c.id()
	c.send(g.wm, 2, xa, sa)
	c.send(g.wm, 2, xb, sb)
	c.send(g.wm, 1, pos)
	c.send(pos, 1, 100, 50)
	c.send(xa, 2, pa, xb, pos)
	c.send(xb, 2, pb, xa, pos)
	c.mustDrop("popups that are each other's parent")
	sceneOf(t, s)
	serves(t, s)
}

func TestSubsurfaceOfItselfIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, sub := c.surface(g), c.id()
	c.send(g.subcompositor, 1, sub, surf, surf)
	c.send(sub, 5)
	c.show(g, surf, 16, 16)
	c.mustDrop("a surface that is its own subsurface parent")
	sceneOf(t, s)
	serves(t, s)
}

func TestSubsurfaceCycleIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	sa, _, _ := c.toplevel(g, 64, 64)
	sb, subB, subA := c.surface(g), c.id(), c.id()
	c.send(g.subcompositor, 1, subB, sb, sa)
	c.send(subB, 5)
	c.show(g, sb, 16, 16)
	c.send(g.subcompositor, 1, subA, sa, sb)
	c.send(subA, 5)
	c.send(sa, 6)
	c.mustDrop("a subsurface cycle")
	sceneOf(t, s)
	serves(t, s)
}

func TestSubsurfaceRoleOnAWindowIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	top, _, _ := c.toplevel(g, 64, 64)
	other, sub := c.surface(g), c.id()
	c.send(g.subcompositor, 1, sub, top, other)
	c.mustDrop("a window surface turned into a subsurface")
	sceneOf(t, s)
}

func TestSecondXdgSurfaceOnASurfaceIsRejected(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, _, _ := c.toplevel(g, 64, 64)
	second := c.id()
	c.send(g.wm, 2, second, surf)
	c.send(second, 0)
	c.mustDrop("a second xdg_surface on one wl_surface")
	if sc := sceneOf(t, s); len(sc.Layers) != 0 {
		t.Fatalf("%d layers left after the client was dropped", len(sc.Layers))
	}
	serves(t, s)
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

func TestBufferSizeIsLimited(t *testing.T) {
	for _, dim := range [][2]int{{maxBufferSide + 1, 1}, {1, maxBufferSide + 1}, {0, 4}, {4, -4}} {
		s := startServer(t)
		c := dial(t, s)
		g := c.globals()
		pool := c.id()
		c.send(g.shm, 0, pool, wlFD(memfd(t, 4096)), 4096)
		c.send(pool, 0, c.id(), 0, dim[0], dim[1], dim[0]*4, uint32(1))
		if !c.dropped(3 * time.Second) {
			t.Errorf("a buffer of %dx%d was accepted", dim[0], dim[1])
		}
	}
}

func TestPoolCannotShrink(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	pool := c.id()
	c.send(g.shm, 0, pool, wlFD(memfd(t, 8192)), 8192)
	c.send(pool, 2, 16384)
	if !c.sync() {
		t.Fatal("growing a pool was refused")
	}
	c.send(pool, 2, 4096)
	c.mustDrop("a pool resized to a smaller size")
}

func TestRequestToAnUnknownObjectDropsTheClient(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	c.globals()
	c.send(4000, 1, uint32(1))
	c.mustDrop("a request to an object that does not exist")
	serves(t, s)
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

func TestSilentSelectionSourceIsGivenUpOn(t *testing.T) {
	s := startServer(t)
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
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, err := unix.Write(w, []byte("x"))
		if err == unix.EPIPE {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server still waits for a source that sends nothing (write: %v)", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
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

func TestNewObjectIDsAreValidated(t *testing.T) {
	cases := map[string]func(c *wlClient, g wlGlobals){
		"zero id":       func(c *wlClient, g wlGlobals) { c.send(g.compositor, 0, uint32(0)) },
		"id in use":     func(c *wlClient, g wlGlobals) { c.send(g.compositor, 0, g.compositor) },
		"server range":  func(c *wlClient, g wlGlobals) { c.send(g.compositor, 0, uint32(serverIDBase+5)) },
		"pool id reuse": func(c *wlClient, g wlGlobals) { c.send(g.shm, 0, g.shm, wlFD(memfd(c.t, 4096)), 4096) },
	}
	for name, run := range cases {
		s := startServer(t)
		c := dial(t, s)
		g := c.globals()
		if !c.sync() {
			t.Fatal("setup failed")
		}
		run(c, g)
		if !c.dropped(3 * time.Second) {
			t.Errorf("%s: the client was not disconnected", name)
		}
	}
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

func TestDestroyedSurfaceDeletesItsPendingFrameCallbacks(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, pending, cached, sub, child := c.surface(g), c.id(), c.id(), c.id(), c.surface(g)
	c.send(surf, 3, pending)
	c.send(surf, 0)
	c.send(g.subcompositor, 1, sub, child, c.surface(g))
	c.send(child, 3, cached)
	c.send(child, 6)
	c.send(child, 0)
	if !c.sync() {
		t.Fatal("destroying a surface dropped the client")
	}
	deleted := map[uint32]bool{}
	for _, e := range c.events {
		if e.obj == 1 && e.op == 1 && len(e.body) >= 4 {
			deleted[order.Uint32(e.body)] = true
		}
	}
	if !deleted[pending] {
		t.Error("a frame callback requested but not committed was not deleted with its surface")
	}
	if !deleted[cached] {
		t.Error("a frame callback of a cached subsurface commit was not deleted with its surface")
	}
	sceneOf(t, s)
}

func TestSubsurfacePositionWaitsForTheParentCommit(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	top, _, _ := c.toplevel(g, 64, 64)
	child, sub := c.surface(g), c.id()
	c.send(g.subcompositor, 1, sub, child, top)
	c.send(sub, 5)
	c.show(g, child, 8, 8)
	c.send(sub, 1, 10, 20)
	c.send(top, 6)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	at := func() image.Point {
		sc := sceneOf(t, s)
		for _, l := range sc.Layers {
			if l.Img.Bounds().Dx() == 8 {
				return l.Pos
			}
		}
		t.Fatal("the subsurface is not in the scene")
		return image.Point{}
	}
	if got := at(); got != image.Pt(10, 20) {
		t.Fatalf("subsurface at %v, want (10,20)", got)
	}
	c.send(sub, 1, 30, 40)
	if !c.sync() {
		t.Fatal("set_position dropped the client")
	}
	if got := at(); got != image.Pt(10, 20) {
		t.Fatalf("subsurface moved to %v before its parent was committed", got)
	}
	c.send(top, 6)
	if !c.sync() {
		t.Fatal("commit dropped the client")
	}
	if got := at(); got != image.Pt(30, 40) {
		t.Fatalf("subsurface at %v after the parent commit, want (30,40)", got)
	}
}

func TestArrayLengthNearTheIntegerLimit(t *testing.T) {
	for _, n := range []uint32{0x7ffffffe, 0x7fffffff, 0xfffffffd, 0xffffffff} {
		body := order.AppendUint32(nil, n)
		body = append(body, 1, 2, 3, 4)
		r := &reader{c: &client{}, b: body}
		if v := r.bytes(); v != nil || !r.bad {
			t.Errorf("length %#x: got %d bytes, bad=%v", n, len(v), r.bad)
		}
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

func TestSceneStaysAvailableDuringCommits(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	surf, _, _ := c.toplevel(g, 512, 512)
	if !c.sync() {
		t.Fatal("setup failed")
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				s.Scene()
				s.PointerMotion(10, 10)
			}
		}
	}()
	for i := 0; i < 40; i++ {
		c.show(g, surf, 512, 512)
	}
	ok := c.sync()
	close(stop)
	<-done
	if !ok {
		t.Fatal("commits dropped the client")
	}
	if sc := sceneOf(t, s); len(sc.Layers) != 1 || sc.Layers[0].Img.Bounds().Dx() != 512 {
		t.Fatalf("unexpected scene after the commits: %d layers", len(sc.Layers))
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

func configures(c *wlClient, top uint32) (out []image.Point) {
	for _, e := range c.events {
		if e.obj == top && e.op == 0 && len(e.body) >= 8 {
			out = append(out, image.Pt(int(int32(order.Uint32(e.body))), int(int32(order.Uint32(e.body[4:])))))
		}
	}
	return out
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

func TestClosingTheMainWindowPromotesTheNextOne(t *testing.T) {
	s := startServer(t)
	c := dial(t, s)
	g := c.globals()
	kbd := c.id()
	c.send(g.seat, 1, kbd)
	_, xs1, top1 := c.toplevel(g, 64, 64)
	surf2, _, top2 := c.toplevel(g, 48, 48)
	if !c.sync() || !s.Ready() {
		t.Fatal("setup failed")
	}
	before := len(configures(c, top2))
	c.send(top1, 0)
	c.send(xs1, 0)
	if !c.sync() {
		t.Fatal("closing a window dropped the client")
	}
	if !s.Ready() {
		t.Fatal("the view is not ready although the browser still has a window")
	}
	got := configures(c, top2)
	if len(got) <= before || got[len(got)-1] != image.Pt(800, 600) {
		t.Fatalf("the remaining window was configured as %v, want the size of the view", got)
	}
	c.show(g, surf2, 800, 600)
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
	if focus == nil || focus.id != surf2 {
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

func offersSeen(c *wlClient, dev uint32) (n int) {
	for _, e := range c.events {
		if e.obj == dev && e.op == 5 {
			n++
		}
	}
	return n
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

func TestPasteFromAPageWithoutFocusIsRefused(t *testing.T) {
	s := startServer(t)
	c, _, dev := pasteClient(t, s)
	fd := askPaste(t, c, lastOffer(t, c, dev))
	if got, done := pasted(t, fd, 3*time.Second); !done || got != "" {
		t.Fatalf("a page without focus pasted %q (finished %v)", got, done)
	}
	if s.PasteExpected() {
		t.Fatal("a page without focus made the host clipboard be read")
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

func TestEventsForAClientThatJustLeftAreDropped(t *testing.T) {
	for round := 0; round < 400; round++ {
		pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		near := os.NewFile(uintptr(pair[0]), "near")
		conn, err := net.FileConn(near)
		_ = near.Close()
		if err != nil {
			t.Fatal(err)
		}
		c := &client{conn: conn.(*net.UnixConn), wwake: make(chan struct{}, 1)}
		done := make(chan struct{})
		go func() {
			c.writer()
			close(done)
		}()
		_ = unix.Close(pair[1])
		for i := 0; i < 200; i++ {
			c.enqueue(packet{b: make([]byte, 16)})
		}
		c.stopWriter()
		_ = conn.Close()
		<-done
	}
}
