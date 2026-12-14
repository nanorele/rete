//go:build linux

package wlnest

import (
	"errors"
	"image"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"rete/pkg/debuglog"

	"golang.org/x/sys/unix"
)

func logLine(parts ...string) { debuglog.Print(parts...) }

func u32s(v uint32) string { return strconv.FormatUint(uint64(v), 10) }

func panicText(r any) string {
	switch v := r.(type) {
	case error:
		return v.Error()
	case string:
		return v
	}
	return reflect.TypeOf(r).String()
}

func parseSocketName(name string) (pid, n int, ok bool) {
	rest, found := strings.CutPrefix(name, "rete-")
	if !found {
		return 0, 0, false
	}
	a, b, found := strings.Cut(rest, "-")
	if !found {
		return 0, 0, false
	}
	pid, err1 := strconv.Atoi(a)
	n, err2 := strconv.Atoi(b)
	return pid, n, err1 == nil && err2 == nil
}

type object interface {
	request(c *client, id uint32, op uint16, r *reader)
}

type global struct {
	iface   string
	version uint32
	bind    func(c *client, id, version uint32)
}

type Server struct {
	mu       sync.Mutex
	ln       *net.UnixListener
	name     string
	path     string
	closed   bool
	clients  []*client
	globals  []global
	serial   uint32
	started  time.Time
	gen      uint64
	size     image.Point
	onDirty  func()
	onCopy   func(string)
	toplevel *xdgToplevel
	popups   []*xdgPopup
	parent   string
	hidden   bool
	patience time.Duration
	drag     *dragState
	wake     chan struct{}

	keymap       []byte
	keymapFormat uint32
	mods         [4]uint32

	pointerFocus *surface
	pointerPos   [2]float64
	pointerDown  int
	scrolling    uint64
	cursor       *surface
	cursorHot    image.Point
	cursorSet    bool
	clientSeq    uint32
	tops         []*xdgToplevel
	moving       *xdgToplevel
	moveFrom     image.Point
	scale        int
	keyFocus     *surface
	routeKeys    bool
	held         []uint32
	clipboard    string
	hasClipboard bool
	wantHost     bool
	pastes       []*os.File
	pasteGen     uint64
	copiedAt     time.Time
	selection    *dataSource
}

type client struct {
	s    *Server
	conn *net.UnixConn
	objs map[uint32]object
	in   []byte
	fds  []int
	out  []byte
	dead bool
	next uint32

	wmu     sync.Mutex
	queue   []packet
	queued  int
	wclosed bool
	wwake   chan struct{}

	num uint32

	outputs       []uint32
	outputVersion uint32
	pointers      []pointerRef
	keyboards     []uint32
	dataDevices   []uint32
	dataVersion   uint32
	offers        map[uint32]*dataOffer
}

func Usable() error {
	_, err := runtimeDir()
	return err
}

func runtimeDir() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || int(st.Uid) != os.Getuid() || info.Mode().Perm()&0o077 != 0 {
		return "", errors.New(dir + " is not a directory private to this user")
	}
	return dir, nil
}

func Listen(size image.Point) (*Server, error) {
	dir, err := runtimeDir()
	if err != nil {
		return nil, err
	}
	if size.X <= 0 || size.Y <= 0 {
		size = image.Pt(1280, 800)
	}
	sweepStale(dir)
	s := &Server{started: time.Now(), size: size, wake: make(chan struct{}, 1), scale: 1, patience: transferTimeout}
	for i := 0; i < 64; i++ {
		name := "rete-" + strconv.Itoa(os.Getpid()) + "-" + strconv.Itoa(i)
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); err == nil {
			continue
		}
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			continue
		}
		if err := os.Chmod(path, 0o600); err != nil {
			_ = ln.Close()
			return nil, err
		}
		s.ln, s.name, s.path = ln, name, path
		break
	}
	if s.ln == nil {
		return nil, errors.New("no free Wayland socket name")
	}
	s.globals = []global{
		{"wl_compositor", 4, bindCompositor},
		{"wl_subcompositor", 1, bindSubcompositor},
		{"wl_shm", 1, bindShm},
		{"wl_output", 2, bindOutput},
		{"wl_seat", 5, bindSeat},
		{"wl_data_device_manager", 3, bindDataDeviceManager},
		{"xdg_wm_base", 2, bindWmBase},
	}
	go s.accept()
	go s.tick()
	return s, nil
}

func sweepStale(dir string) {
	names, err := filepath.Glob(filepath.Join(dir, "rete-*-*"))
	if err != nil {
		return
	}
	for _, path := range names {
		pid, _, ok := parseSocketName(filepath.Base(path))
		if !ok || pid <= 0 || pid == os.Getpid() {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSocket == 0 {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
			continue
		}
		if err := unix.Kill(pid, 0); err != unix.ESRCH {
			continue
		}
		if conn, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
			_ = conn.Close()
			continue
		}
		_ = os.Remove(path)
	}
}

func (s *Server) Display() string { return s.name }

func (s *Server) SetParentHandle(handle string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if handle == "" || s.parent != "" {
		return
	}
	s.parent = handle
	s.globals = append(s.globals, global{"zxdg_exporter_v1", 1, bindExporter}, global{"zxdg_exporter_v2", 1, bindExporter})
}

func bindExporter(c *client, id, _ uint32) { c.add(id, exporterObj{}) }

type exporterObj struct{}

func (exporterObj) request(c *client, id uint32, op uint16, r *reader) {
	switch op {
	case 0:
		c.remove(id)
	case 1:
		exported := r.u32()
		if c.add(exported, simpleObj{destroyOp: 0}) {
			c.ev(exported, 0).str(c.s.parent).end()
		}
	}
}

func (s *Server) OnDirty(fn func()) {
	s.mu.Lock()
	s.onDirty = fn
	s.mu.Unlock()
}

func (s *Server) OnCopy(fn func(string)) {
	s.mu.Lock()
	s.onCopy = fn
	s.mu.Unlock()
}

func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	clients := s.clients
	s.clients = nil
	s.servePastes("")
	s.mu.Unlock()
	s.presented()
	_ = s.ln.Close()
	_ = os.Remove(s.path)
	for _, c := range clients {
		_ = c.conn.Close()
	}
}

func (s *Server) accept() {
	for {
		conn, err := s.ln.AcceptUnix()
		if err != nil {
			return
		}
		c := &client{s: s, conn: conn, objs: make(map[uint32]object), next: serverIDBase, offers: make(map[uint32]*dataOffer), wwake: make(chan struct{}, 1)}
		c.objs[1] = displayObj{}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.clientSeq++
		c.num = s.clientSeq
		s.clients = append(s.clients, c)
		s.mu.Unlock()
		go c.writer()
		go c.serve()
	}
}

func (c *client) serve() {
	buf := make([]byte, 64<<10)
	oob := make([]byte, unix.CmsgSpace(4*28))
	for {
		n, fds, err := readMsg(c.conn, buf, oob)
		s := c.s
		s.mu.Lock()
		c.fds = append(c.fds, fds...)
		if err == nil && n > 0 && !c.dead {
			c.in = append(c.in, buf[:n]...)
			c.guarded()
		}
		if err != nil || n == 0 || c.dead {
			logLine("wlnest: client gone (read ", strconv.Itoa(n), " bytes, dead ", strconv.FormatBool(c.dead), "): ", debuglog.Err(err))
			s.dropClient(c)
			s.mu.Unlock()
			return
		}
		for _, other := range s.clients {
			other.flush()
		}
		s.mu.Unlock()
	}
}

func (c *client) guarded() {
	defer func() {
		if r := recover(); r != nil {
			c.fail("a request handler failed: ", panicText(r))
		}
	}()
	c.dispatch()
}

func (c *client) fail(parts ...string) {
	if c.dead {
		return
	}
	logLine(append([]string{"wlnest: client dropped: "}, parts...)...)
	c.dead = true
}

func (c *client) dispatch() {
	for len(c.in) >= 8 && !c.dead {
		id := order.Uint32(c.in)
		op := order.Uint16(c.in[4:])
		size := int(order.Uint16(c.in[6:]))
		if size < 8 {
			c.fail("request of ", strconv.Itoa(size), " bytes on object ", u32s(id))
			break
		}
		if len(c.in) < size {
			break
		}
		body := c.in[8:size]
		obj := c.objs[id]
		if obj == nil {
			c.fail("request ", strconv.Itoa(int(op)), " to object ", u32s(id), ", which does not exist")
			break
		}
		r := &reader{c: c, b: body}
		obj.request(c, id, op, r)
		if r.bad {
			logLine("wlnest: malformed request ", strconv.Itoa(int(op)), " on object ", u32s(id), " (", reflect.TypeOf(obj).String(), ")")
		}
		if len(c.fds) > maxPendingFDs {
			c.fail(strconv.Itoa(len(c.fds)), " file descriptors nobody asked for")
			break
		}
		c.in = c.in[size:]
	}
	if len(c.in) == 0 {
		c.in = nil
	}
}

func (s *Server) dropClient(c *client) {
	c.dead = true
	c.stopWriter()
	_ = c.conn.Close()
	for _, fd := range c.fds {
		_ = unix.Close(fd)
	}
	c.fds = nil
	for i, other := range s.clients {
		if other == c {
			s.clients = append(s.clients[:i], s.clients[i+1:]...)
			break
		}
	}
	s.purge(c)
	objs := c.objs
	c.objs = nil
	for _, obj := range objs {
		if d, ok := obj.(interface{ gone(c *client) }); ok {
			d.gone(c)
		}
	}
	s.syncKeyFocus()
	for _, other := range s.clients {
		other.flush()
	}
	s.dirty()
}

func (s *Server) purge(c *client) {
	tops := s.tops[:0]
	for _, t := range s.tops {
		if t.xs.c != c {
			tops = append(tops, t)
		}
	}
	s.tops = tops
	popups := s.popups[:0]
	for _, p := range s.popups {
		if p.xs.c != c {
			popups = append(popups, p)
		}
	}
	s.popups = popups
	if t := s.toplevel; t != nil && t.xs.c == c {
		s.toplevel = nil
		s.promote()
	}
	if t := s.moving; t != nil && t.xs.c == c {
		s.moving = nil
	}
	if f := s.pointerFocus; f != nil && f.c == c {
		s.pointerFocus, s.pointerDown = nil, 0
	}
	if f := s.keyFocus; f != nil && f.c == c {
		s.keyFocus, s.held = nil, nil
	}
	if f := s.cursor; f != nil && f.c == c {
		s.cursor, s.cursorSet = nil, false
	}
	if d := s.drag; d != nil && d.c == c {
		s.drag = nil
	}
	if d := s.selection; d != nil && d.c == c {
		s.selection = nil
	}
}

func (c *client) add(id uint32, obj object) bool {
	switch {
	case c.objs == nil:
		return false
	case id == 0 || id >= serverIDBase:
		c.fail("object id 0x", strconv.FormatUint(uint64(id), 16), " is not the client's to give")
		return false
	case c.objs[id] != nil:
		c.fail("object id ", u32s(id), " is already in use")
		return false
	}
	c.objs[id] = obj
	return true
}

func (c *client) addOwn(obj object) (uint32, bool) {
	if c.objs == nil {
		return 0, false
	}
	id := c.newID()
	c.objs[id] = obj
	return id, true
}

func (c *client) remove(id uint32) {
	if c.objs == nil {
		return
	}
	if _, ok := c.objs[id]; !ok {
		return
	}
	delete(c.objs, id)
	if id < serverIDBase {
		c.ev(1, 1).u(id).end()
	}
}

func (c *client) newID() uint32 {
	id := c.next
	c.next++
	return id
}

func (s *Server) nextSerial() uint32 {
	s.serial++
	return s.serial
}

func (s *Server) now() uint32 { return uint32(time.Since(s.started).Milliseconds()) }

func (s *Server) dirty() {
	s.gen++
	if s.onDirty != nil && !s.hidden {
		fn := s.onDirty
		fn()
	}
}

func (s *Server) tick() {
	const paced, resting = 100 * time.Millisecond, time.Second
	timer := time.NewTimer(paced)
	defer timer.Stop()
	var last time.Time
	for {
		select {
		case <-s.wake:
		case <-timer.C:
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		wait := paced
		if s.hidden {
			wait = resting
		}
		if !s.hidden || time.Since(last) >= resting {
			last = time.Now()
			s.sendFrames()
		}
		s.mu.Unlock()
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(wait)
	}
}

func (s *Server) sendFrames() {
	now := s.now()
	for _, c := range s.clients {
		for _, obj := range c.objs {
			surf, ok := obj.(*surface)
			if !ok || len(surf.frames) == 0 {
				continue
			}
			for _, id := range surf.frames {
				c.ev(id, 0).u(now).end()
				c.remove(id)
			}
			surf.frames = nil
		}
		c.flush()
	}
}

func (s *Server) presented() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type displayObj struct{}

func (displayObj) request(c *client, _ uint32, op uint16, r *reader) {
	switch op {
	case 0:
		id := r.u32()
		c.ev(id, 0).u(c.s.nextSerial()).end()
		c.ev(1, 1).u(id).end()
	case 1:
		id := r.u32()
		if !c.add(id, registryObj{}) {
			return
		}
		for i, g := range c.s.globals {
			c.ev(id, 0).u(uint32(i + 1)).str(g.iface).u(g.version).end()
		}
	}
}

type registryObj struct{}

func (registryObj) request(c *client, _ uint32, op uint16, r *reader) {
	if op != 0 {
		return
	}
	name := r.u32()
	iface := r.str()
	version := r.u32()
	id := r.u32()
	if name == 0 || int(name) > len(c.s.globals) || c.s.globals[name-1].iface != iface || version == 0 {
		c.fail("bind of global ", u32s(name), " as ", strconv.Quote(iface), " version ", u32s(version))
		return
	}
	g := c.s.globals[name-1]
	g.bind(c, id, min(version, g.version))
}

type callbackObj struct{}

func (callbackObj) request(*client, uint32, uint16, *reader) {}

type simpleObj struct{ destroyOp uint16 }

func (o simpleObj) request(c *client, id uint32, op uint16, _ *reader) {
	if op == o.destroyOp {
		c.remove(id)
	}
}
