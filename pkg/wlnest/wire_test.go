//go:build linux

package wlnest

import (
	"net"
	"os"
	"runtime/debug"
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

type wlClient struct {
	t      *testing.T
	conn   *net.UnixConn
	next   uint32
	in     []byte
	events []wireEvent
	fds    []int
	eof    bool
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

func TestMessageRoundTrip(t *testing.T) {
	c := &client{}
	c.ev(7, 3).u(42).i(-5).fixed(1.5).str("text").arr([]byte{1, 2, 3}).end()
	b := c.out
	if id, op, size := order.Uint32(b), order.Uint16(b[4:]), int(order.Uint16(b[6:])); id != 7 || op != 3 || size != len(b) {
		t.Fatalf("header: id %d op %d size %d of %d", id, op, size, len(b))
	}
	if len(b)%4 != 0 {
		t.Fatalf("message of %d bytes is not padded", len(b))
	}
	r := &reader{c: c, b: b[8:]}
	if v := r.u32(); v != 42 {
		t.Errorf("u32 = %d", v)
	}
	if v := r.i32(); v != -5 {
		t.Errorf("i32 = %d", v)
	}
	if v := r.fixed(); v != 1.5 {
		t.Errorf("fixed = %v", v)
	}
	if v := r.str(); v != "text" {
		t.Errorf("str = %q", v)
	}
	if v := r.bytes(); len(v) != 3 || v[2] != 3 {
		t.Errorf("bytes = %v", v)
	}
	if r.bad {
		t.Error("reader flagged a well-formed message")
	}
	r.u32()
	if !r.bad {
		t.Error("reading past the end was not flagged")
	}
}
