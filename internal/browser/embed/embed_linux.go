//go:build linux && !nox11

package embed

/*
#cgo pkg-config: x11
#include <stdlib.h>
#include <string.h>
#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <X11/Xutil.h>

static Display *rete_embed_display;
static XErrorHandler rete_embed_previous;

static int rete_embed_on_error(Display *dpy, XErrorEvent *err) {
	if (dpy == rete_embed_display || rete_embed_previous == NULL) {
		return 0;
	}
	return rete_embed_previous(dpy, err);
}

static Display *rete_embed_open(void) {
	Display *dpy = XOpenDisplay(NULL);
	if (dpy == NULL) {
		return NULL;
	}
	rete_embed_display = dpy;
	rete_embed_previous = XSetErrorHandler(rete_embed_on_error);
	return dpy;
}

static int rete_embed_type(XEvent *ev) {
	return ev->type;
}

static Window rete_embed_parent(Display *dpy, Window w) {
	Window root = 0, parent = 0, *kids = NULL;
	unsigned int n = 0;
	if (!XQueryTree(dpy, w, &root, &parent, &kids, &n)) {
		return 0;
	}
	if (kids != NULL) {
		XFree(kids);
	}
	return parent;
}

static int rete_embed_children(Display *dpy, Window w, Window **out) {
	Window root = 0, parent = 0;
	unsigned int n = 0;
	*out = NULL;
	if (!XQueryTree(dpy, w, &root, &parent, out, &n)) {
		*out = NULL;
		return 0;
	}
	return (int)n;
}

static long rete_embed_cardinal(Display *dpy, Window w, Atom prop) {
	Atom type = None;
	int format = 0;
	unsigned long n = 0, left = 0;
	unsigned char *data = NULL;
	long v = -1;
	if (XGetWindowProperty(dpy, w, prop, 0, 1, False, XA_CARDINAL, &type, &format, &n, &left, &data) != Success) {
		return -1;
	}
	if (data != NULL) {
		if (type == XA_CARDINAL && format == 32 && n == 1) {
			v = *(long *)data;
		}
		XFree(data);
	}
	return v;
}

static int rete_embed_text(Display *dpy, Window w, Atom prop, char *buf, int size) {
	Atom type = None;
	int format = 0;
	unsigned long n = 0, left = 0;
	unsigned char *data = NULL;
	buf[0] = 0;
	if (XGetWindowProperty(dpy, w, prop, 0, 64, False, AnyPropertyType, &type, &format, &n, &left, &data) != Success) {
		return 0;
	}
	if (data == NULL) {
		return 0;
	}
	if (format == 8 && n > 0) {
		int len = (int)n < size - 1 ? (int)n : size - 1;
		memcpy(buf, data, len);
		buf[len] = 0;
	}
	XFree(data);
	return buf[0] != 0;
}

static int rete_embed_attrs(Display *dpy, Window w, int *width, int *height, int *mapped, int *override) {
	XWindowAttributes a;
	if (!XGetWindowAttributes(dpy, w, &a)) {
		return 0;
	}
	*width = a.width;
	*height = a.height;
	*mapped = a.map_state != IsUnmapped;
	*override = a.override_redirect;
	return 1;
}

static int rete_embed_managed(Display *dpy, Window w, Atom wm_state) {
	Atom type = None;
	int format = 0;
	unsigned long n = 0, left = 0;
	unsigned char *data = NULL;
	int managed = 0;
	if (XGetWindowProperty(dpy, w, wm_state, 0, 2, False, wm_state, &type, &format, &n, &left, &data) != Success) {
		return 0;
	}
	if (data != NULL) {
		if (type == wm_state && format == 32 && n >= 1) {
			managed = *(long *)data != WithdrawnState;
		}
		XFree(data);
	}
	return managed;
}

static void rete_embed_override(Display *dpy, Window w, int on) {
	XSetWindowAttributes a;
	memset(&a, 0, sizeof(a));
	a.override_redirect = on ? True : False;
	XChangeWindowAttributes(dpy, w, CWOverrideRedirect, &a);
}

static void rete_embed_withdraw(Display *dpy, Window root, Window w) {
	XEvent ev;
	XUnmapWindow(dpy, w);
	memset(&ev, 0, sizeof(ev));
	ev.xunmap.type = UnmapNotify;
	ev.xunmap.event = root;
	ev.xunmap.window = w;
	ev.xunmap.from_configure = False;
	XSendEvent(dpy, root, False, SubstructureRedirectMask | SubstructureNotifyMask, &ev);
}

static Window rete_embed_container(Display *dpy, Window host, int w, int h) {
	XSetWindowAttributes a;
	memset(&a, 0, sizeof(a));
	a.background_pixel = 0;
	a.event_mask = SubstructureRedirectMask | SubstructureNotifyMask;
	Window c = XCreateWindow(dpy, host, 0, 0, w, h, 0, CopyFromParent, InputOutput, CopyFromParent, CWBackPixel | CWEventMask, &a);
	if (c == 0) {
		return 0;
	}
	XGrabButton(dpy, AnyButton, AnyModifier, c, False, ButtonPressMask, GrabModeSync, GrabModeAsync, None, None);
	XSelectInput(dpy, host, StructureNotifyMask);
	return c;
}

static void rete_embed_configure(Display *dpy, Window root, Window w, int width, int height) {
	int x = 0, y = 0;
	Window child = 0;
	XEvent ev;
	if (!XTranslateCoordinates(dpy, w, root, 0, 0, &x, &y, &child)) {
		return;
	}
	memset(&ev, 0, sizeof(ev));
	ev.xconfigure.type = ConfigureNotify;
	ev.xconfigure.event = w;
	ev.xconfigure.window = w;
	ev.xconfigure.x = x;
	ev.xconfigure.y = y;
	ev.xconfigure.width = width;
	ev.xconfigure.height = height;
	ev.xconfigure.above = None;
	ev.xconfigure.override_redirect = False;
	XSendEvent(dpy, w, False, StructureNotifyMask, &ev);
}

static void rete_embed_delete(Display *dpy, Window w, Atom protocols, Atom delete) {
	XEvent ev;
	memset(&ev, 0, sizeof(ev));
	ev.xclient.type = ClientMessage;
	ev.xclient.window = w;
	ev.xclient.message_type = protocols;
	ev.xclient.format = 32;
	ev.xclient.data.l[0] = (long)delete;
	ev.xclient.data.l[1] = CurrentTime;
	XSendEvent(dpy, w, False, NoEventMask, &ev);
}

static int rete_embed_rows(const unsigned char *src, int stride, int msb, int width, int height, unsigned char *out) {
	int ri = msb ? 1 : 2, gi = msb ? 2 : 1, bi = msb ? 3 : 0;
	int x, y, any = 0;
	for (y = 0; y < height; y++) {
		const unsigned char *s = src + (size_t)y * stride;
		unsigned char *d = out + (size_t)y * width * 4;
		for (x = 0; x < width; x++, s += 4, d += 4) {
			unsigned char r = s[ri], g = s[gi], b = s[bi];
			any |= r | g | b;
			d[0] = r;
			d[1] = g;
			d[2] = b;
			d[3] = 0xff;
		}
	}
	return any != 0;
}

static int rete_embed_grab(Display *dpy, Window w, int width, int height, unsigned char *out) {
	XImage *img = XGetImage(dpy, w, 0, 0, width, height, AllPlanes, ZPixmap);
	int x, y, any = 0;
	if (img == NULL) {
		return 0;
	}
	if (img->bits_per_pixel != 32) {
		XDestroyImage(img);
		return 0;
	}
	if (img->red_mask == 0xff0000 && img->green_mask == 0xff00 && img->blue_mask == 0xff && img->bytes_per_line >= width * 4) {
		any = rete_embed_rows((const unsigned char *)img->data, img->bytes_per_line, img->byte_order == MSBFirst, width, height, out);
		XDestroyImage(img);
		return any;
	}
	for (y = 0; y < height; y++) {
		unsigned char *dst = out + (size_t)y * width * 4;
		for (x = 0; x < width; x++) {
			unsigned long p = XGetPixel(img, x, y);
			unsigned char r = (p >> 16) & 0xff, g = (p >> 8) & 0xff, b = p & 0xff;
			any |= r | g | b;
			dst[x * 4] = r;
			dst[x * 4 + 1] = g;
			dst[x * 4 + 2] = b;
			dst[x * 4 + 3] = 0xff;
		}
	}
	XDestroyImage(img);
	return any != 0;
}
*/
import "C"

import (
	"errors"
	"image"
	"image/color"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"rete/internal/browser/engine"
	"rete/pkg/debuglog"
	"rete/pkg/proc"

	"golang.org/x/sys/unix"
)

const Supported = false

const RevealAfterFrame = true

func (v *View) Env() []string {
	if v == nil {
		return nil
	}
	if v.nest != nil {
		return []string{"WAYLAND_DISPLAY=" + v.nest.srv.Display(), "MOZ_ENABLE_WAYLAND=1", "GDK_BACKEND=wayland"}
	}
	return []string{"MOZ_ENABLE_WAYLAND=0", "GDK_BACKEND=x11"}
}

var errEmbedUnsupported = errors.New("embedding browser windows is not supported for this browser")

var initialViewSize = image.Pt(1280, 800)

type Host struct {
	Handle     uintptr
	Run        func(func())
	Wayland    bool
	Invalidate func()
	Parent     func() (string, func())
}

func (h Host) nested() bool { return h.Handle == 0 && h.Wayland }

func (h Host) valid() bool { return (h.Handle != 0 || h.Wayland) && h.Run != nil }

func HostPending(Host) bool { return false }

func CanHost(kind engine.Kind, host Host) bool {
	if !host.valid() || kind.Chromium() {
		return false
	}
	if host.nested() {
		return nestUsable()
	}
	return xserver() != nil
}

type xconn struct {
	mu    sync.Mutex
	dpy   *C.Display
	root  C.Window
	fd    int
	views map[C.Window]*View

	netWMPID   C.Atom
	wmState    C.Atom
	windowRole C.Atom
	protocols  C.Atom
	deleteWin  C.Atom
	netWMName  C.Atom
}

var (
	xOnce sync.Once
	xConn *xconn
)

func xserver() *xconn {
	xOnce.Do(func() {
		if os.Getenv("DISPLAY") == "" {
			return
		}
		dpy := C.rete_embed_open()
		if dpy == nil {
			return
		}
		x := &xconn{
			dpy:   dpy,
			root:  C.XDefaultRootWindow(dpy),
			fd:    int(C.XConnectionNumber(dpy)),
			views: make(map[C.Window]*View),
		}
		x.netWMPID = x.atom("_NET_WM_PID")
		x.wmState = x.atom("WM_STATE")
		x.windowRole = x.atom("WM_WINDOW_ROLE")
		x.protocols = x.atom("WM_PROTOCOLS")
		x.deleteWin = x.atom("WM_DELETE_WINDOW")
		x.netWMName = x.atom("_NET_WM_NAME")
		xConn = x
		go x.pump()
	})
	return xConn
}

func (x *xconn) atom(name string) C.Atom {
	cs := C.CString(name)
	defer C.free(unsafe.Pointer(cs))
	return C.XInternAtom(x.dpy, cs, C.False)
}

func (x *xconn) pump() {
	fds := []unix.PollFd{{Fd: int32(x.fd), Events: unix.POLLIN}}
	for {
		_, err := unix.Poll(fds, 100)
		if err != nil && err != unix.EINTR {
			return
		}
		x.mu.Lock()
		x.drain()
		x.mu.Unlock()
	}
}

func (x *xconn) drain() {
	for C.XPending(x.dpy) > 0 {
		var ev C.XEvent
		C.XNextEvent(x.dpy, &ev)
		switch C.rete_embed_type(&ev) {
		case C.ButtonPress:
			e := (*C.XButtonEvent)(unsafe.Pointer(&ev))
			if v := x.views[e.window]; v != nil && v.frame != 0 && e.button <= C.Button3 {
				C.XSetInputFocus(x.dpy, v.frame, C.RevertToParent, e.time)
			}
			C.XAllowEvents(x.dpy, C.ReplayPointer, e.time)
		case C.MapRequest:
			e := (*C.XMapRequestEvent)(unsafe.Pointer(&ev))
			C.XMapWindow(x.dpy, e.window)
			if v := x.views[e.parent]; v != nil && v.frame == e.window {
				v.mapped = true
			}
		case C.ConfigureRequest:
			e := (*C.XConfigureRequestEvent)(unsafe.Pointer(&ev))
			if v := x.views[e.parent]; v != nil && v.frame == e.window {
				v.place()
				break
			}
			changes := C.XWindowChanges{x: e.x, y: e.y, width: e.width, height: e.height, border_width: e.border_width, sibling: e.above, stack_mode: e.detail}
			C.XConfigureWindow(x.dpy, e.window, C.uint(e.value_mask), &changes)
		case C.ConfigureNotify:
			e := (*C.XConfigureEvent)(unsafe.Pointer(&ev))
			for _, v := range x.views {
				if C.Window(v.Host.Handle) == e.window && v.frame != 0 {
					v.announce()
				}
			}
		case C.DestroyNotify:
			e := (*C.XDestroyWindowEvent)(unsafe.Pointer(&ev))
			for _, v := range x.views {
				if v.frame == e.window {
					v.frame, v.mapped = 0, false
				}
			}
		case C.ReparentNotify:
			e := (*C.XReparentEvent)(unsafe.Pointer(&ev))
			for _, v := range x.views {
				if v.frame == e.window && e.parent != v.container && !v.adopting && !v.released {
					v.adopting = true
					go v.recover(e.window)
				}
			}
		}
	}
	C.XFlush(x.dpy)
}

func (x *xconn) children(w C.Window) []C.Window {
	var kids *C.Window
	n := int(C.rete_embed_children(x.dpy, w, &kids))
	if kids == nil {
		return nil
	}
	defer C.XFree(unsafe.Pointer(kids))
	out := make([]C.Window, n)
	copy(out, unsafe.Slice(kids, n))
	return out
}

func (x *xconn) attrs(w C.Window) (size image.Point, mapped, override, ok bool) {
	var width, height, m, o C.int
	if C.rete_embed_attrs(x.dpy, w, &width, &height, &m, &o) == 0 {
		return image.Point{}, false, false, false
	}
	return image.Pt(int(width), int(height)), m != 0, o != 0, true
}

func (x *xconn) text(w C.Window, prop C.Atom) string {
	var buf [128]C.char
	if C.rete_embed_text(x.dpy, w, prop, &buf[0], C.int(len(buf))) == 0 {
		return ""
	}
	return C.GoString(&buf[0])
}

func (x *xconn) isFrame(w C.Window, tree map[int]bool) bool {
	pid := int(C.rete_embed_cardinal(x.dpy, w, x.netWMPID))
	if pid <= 0 || !tree[pid] {
		return false
	}
	if _, _, override, ok := x.attrs(w); !ok || override {
		return false
	}
	return x.text(w, x.windowRole) == "browser" || x.text(w, C.XA_WM_CLASS) == "Navigator"
}

func (x *xconn) framesOf(tree map[int]bool) []uintptr {
	var out []uintptr
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, top := range x.children(x.root) {
		if x.isFrame(top, tree) {
			out = append(out, uintptr(top))
			continue
		}
		if C.rete_embed_cardinal(x.dpy, top, x.netWMPID) > 0 {
			continue
		}
		for _, inner := range x.children(top) {
			if x.isFrame(inner, tree) {
				out = append(out, uintptr(inner))
			}
		}
	}
	x.drain()
	return out
}

func BrowserFrames(pid int, _ uintptr) []uintptr {
	x := xserver()
	if pid <= 0 || x == nil {
		return nil
	}
	return x.framesOf(proc.Tree(pid))
}

func ClaimFrame(uintptr, uintptr) {}

func FrameTitled(uintptr) bool { return true }

func FrameShown(h uintptr) bool {
	x := xserver()
	if x == nil {
		return false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	_, mapped, _, ok := x.attrs(C.Window(h))
	return ok && mapped
}

func FrameSized(h uintptr) bool {
	x := xserver()
	if x == nil {
		return false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	_, _, _, ok := x.attrs(C.Window(h))
	return ok
}

type FrameScan struct {
	Pid  int
	Host uintptr
	tree map[int]bool
	at   time.Time
}

func (s *FrameScan) Frames() []uintptr {
	x := xserver()
	if s.Pid <= 0 || x == nil {
		return nil
	}
	if s.tree == nil || time.Since(s.at) > 400*time.Millisecond {
		s.tree, s.at = proc.Tree(s.Pid), time.Now()
	}
	return x.framesOf(s.tree)
}

func FrameWidth(h uintptr) int {
	x := xserver()
	if x == nil {
		return 0
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	size, _, _, _ := x.attrs(C.Window(h))
	return size.X
}

func FrameTopInset(uintptr) (int, bool) { return 0, false }

type View struct {
	Host      Host
	nest      *nestView
	x         *xconn
	container C.Window

	frame    C.Window
	adopting bool
	mapped   bool
	rect     image.Rectangle
	visible  bool
	resting  bool
	onScreen bool
	wake     bool
	unseen   bool
	released bool
	backdrop color.NRGBA
}

func New(host Host, chromium bool) (*View, error) {
	if chromium {
		return nil, errEmbedUnsupported
	}
	if host.nested() {
		return newNestView(host)
	}
	x := xserver()
	if x == nil {
		return nil, errEmbedUnsupported
	}
	if !host.valid() {
		return nil, errors.New("app window is not ready")
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	c := C.rete_embed_container(x.dpy, C.Window(host.Handle), C.int(initialViewSize.X), C.int(initialViewSize.Y))
	if c == 0 {
		return nil, errors.New("the page area could not be created")
	}
	v := &View{Host: host, x: x, container: c, rect: image.Rectangle{Max: initialViewSize}}
	x.views[c] = v
	x.drain()
	return v, nil
}

func (v *View) place() {
	if v.frame == 0 {
		return
	}
	w, h := max(v.rect.Dx(), 1), max(v.rect.Dy(), 1)
	C.XMoveResizeWindow(v.x.dpy, v.frame, 0, 0, C.uint(w), C.uint(h))
	C.rete_embed_configure(v.x.dpy, v.x.root, v.frame, C.int(w), C.int(h))
}

func (v *View) announce() {
	if v.frame == 0 {
		return
	}
	C.rete_embed_configure(v.x.dpy, v.x.root, v.frame, C.int(max(v.rect.Dx(), 1)), C.int(max(v.rect.Dy(), 1)))
}

func (v *View) apply() {
	r := v.rect
	w, h := r.Dx(), r.Dy()
	show := v.visible && v.frame != 0 && w > 0 && h > 0
	C.XMoveResizeWindow(v.x.dpy, v.container, C.int(r.Min.X), C.int(r.Min.Y), C.uint(max(w, 1)), C.uint(max(h, 1)))
	v.place()
	if show != v.onScreen {
		if show {
			_, mapped, _, _ := v.x.attrs(v.frame)
			wake := v.wake && mapped
			v.wake = false
			if wake {
				C.XUnmapWindow(v.x.dpy, v.frame)
			}
			C.XMapRaised(v.x.dpy, v.container)
			if wake {
				C.XMapWindow(v.x.dpy, v.frame)
			}
		} else {
			C.XUnmapWindow(v.x.dpy, v.container)
		}
		v.onScreen = show
	}
}

func (v *View) adopt(win C.Window) (wasMapped, ok bool) {
	x := v.x
	for attempt := 0; attempt < 12; attempt++ {
		x.mu.Lock()
		if v.released {
			x.mu.Unlock()
			return wasMapped, false
		}
		_, mapped, _, alive := x.attrs(win)
		if !alive {
			x.mu.Unlock()
			return wasMapped, false
		}
		parent := C.rete_embed_parent(x.dpy, win)
		managed := C.rete_embed_managed(x.dpy, win, x.wmState) != 0
		if parent == v.container && !managed {
			x.mu.Unlock()
			return wasMapped, true
		}
		wasMapped = wasMapped || mapped
		switch {
		case managed || (mapped && parent != x.root && parent != v.container):
			C.rete_embed_withdraw(x.dpy, x.root, win)
		case parent != v.container:
			C.rete_embed_override(x.dpy, win, 1)
			C.XReparentWindow(x.dpy, win, v.container, 0, 0)
			C.rete_embed_override(x.dpy, win, 0)
		}
		C.XSync(x.dpy, C.False)
		x.drain()
		x.mu.Unlock()
		time.Sleep(15 * time.Millisecond)
	}
	return wasMapped, false
}

func (v *View) Attach(child uintptr) (unseen bool) {
	if v.nest != nil {
		return false
	}
	x := v.x
	win := C.Window(child)
	x.mu.Lock()
	if v.released || win == 0 || v.frame != 0 || v.adopting {
		x.mu.Unlock()
		return false
	}
	v.adopting = true
	x.mu.Unlock()
	wasMapped, ok := v.adopt(win)
	x.mu.Lock()
	defer x.mu.Unlock()
	v.adopting = false
	if !ok || v.released {
		debuglog.Print("a browser window (", hexID(child), ") could not be moved into the application window")
		return false
	}
	v.frame, v.mapped, v.unseen = win, wasMapped, !wasMapped
	debuglog.Print("a browser window (", hexID(child), ") was moved into the application window, shown before that: ", strconv.FormatBool(wasMapped))
	if wasMapped {
		C.XMapWindow(x.dpy, win)
	}
	v.apply()
	x.drain()
	return v.unseen
}

func (v *View) recover(win C.Window) {
	x := v.x
	_, ok := v.adopt(win)
	x.mu.Lock()
	defer x.mu.Unlock()
	v.adopting = false
	if v.released || v.frame != win {
		return
	}
	if !ok {
		debuglog.Print("a browser window (", hexID(uintptr(win)), ") left the application window")
		v.frame, v.mapped = 0, false
		return
	}
	C.XMapWindow(x.dpy, win)
	v.place()
	x.drain()
}

func (v *View) Add(uintptr) bool        { return false }
func (v *View) Park(uintptr) bool       { return false }
func (v *View) Show(uintptr) bool       { return false }
func (v *View) PopupOrigin() (int, int) { return 120, 120 }

func (v *View) Drop(child uintptr) {
	if v.nest != nil {
		return
	}
	v.x.mu.Lock()
	if v.frame == C.Window(child) {
		v.frame, v.mapped = 0, false
	}
	v.x.mu.Unlock()
}

func (v *View) window() uintptr {
	if v.nest != nil {
		return 0
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	return uintptr(v.frame)
}

func (v *View) CaughtUnseen() bool {
	if v.nest != nil {
		return true
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	return v.unseen
}

func (v *View) Alive() bool {
	if v == nil {
		return false
	}
	if v.nest != nil {
		return v.nest.alive()
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	if v.released || v.frame == 0 {
		return false
	}
	_, _, _, ok := v.x.attrs(v.frame)
	return ok
}

func (v *View) Ready() bool {
	if v == nil {
		return false
	}
	if v.nest != nil {
		return v.nest.ready()
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	return !v.released && v.frame != 0
}

func (v *View) Visible() bool {
	if v == nil {
		return false
	}
	if v.nest != nil {
		return v.nest.shown()
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	return v.visible && v.frame != 0 && !v.released
}

func (v *View) SetBounds(r image.Rectangle) {
	if v == nil {
		return
	}
	if v.nest != nil {
		v.nest.setBounds(r)
		return
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	if v.released || r == v.rect {
		return
	}
	v.rect = r
	v.apply()
	v.x.drain()
}

func (v *View) SetVisible(on bool) {
	if v == nil {
		return
	}
	if v.nest != nil {
		v.nest.setVisible(on)
		return
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	if v.released || (v.visible == on && !(on && v.resting)) {
		return
	}
	v.visible = on
	if on {
		v.resting = false
	}
	v.apply()
	v.x.drain()
}

func (v *View) Rest() {
	if v == nil {
		return
	}
	if v.nest != nil {
		v.nest.setVisible(false)
		return
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	if v.released || v.resting {
		return
	}
	v.visible, v.resting, v.wake = false, true, true
	v.apply()
	v.x.drain()
}

func (v *View) SetBackground(c color.NRGBA) {
	if v == nil {
		return
	}
	if v.nest != nil {
		return
	}
	c.A = 255
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	if v.released || c == v.backdrop {
		return
	}
	v.backdrop = c
	pixel := C.ulong(0xff)<<24 | C.ulong(c.R)<<16 | C.ulong(c.G)<<8 | C.ulong(c.B)
	C.XSetWindowBackground(v.x.dpy, v.container, pixel)
	C.XClearWindow(v.x.dpy, v.container)
	v.x.drain()
}

func (v *View) Focus() {
	if v == nil {
		return
	}
	if v.nest != nil {
		v.nest.focus()
		return
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	if v.released || v.frame == 0 || !v.onScreen {
		return
	}
	C.XSetInputFocus(v.x.dpy, v.frame, C.RevertToParent, C.CurrentTime)
	v.x.drain()
}

func (v *View) KeepActive() {}

func (v *View) Recheck() {}

func (v *View) BrowserTitle(pid int) string {
	if v != nil && v.nest != nil {
		return v.nest.srv.Title()
	}
	x := xserver()
	if x == nil {
		return ""
	}
	var w C.Window
	if v != nil {
		x.mu.Lock()
		w = v.frame
		x.mu.Unlock()
	}
	if w == 0 {
		if frames := BrowserFrames(pid, 0); len(frames) > 0 {
			w = C.Window(frames[0])
		}
	}
	if w == 0 {
		return ""
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	title := x.text(w, x.netWMName)
	if title == "" {
		title = x.text(w, C.XA_WM_NAME)
	}
	return strings.ToValidUTF8(title, "")
}

func (v *View) CloseBrowser(pid int) {
	if v != nil && v.nest != nil {
		v.nest.srv.CloseToplevels()
		return
	}
	x := xserver()
	if x == nil {
		return
	}
	frames := BrowserFrames(pid, 0)
	x.mu.Lock()
	defer x.mu.Unlock()
	if v != nil && v.frame != 0 {
		frames = append(frames, uintptr(v.frame))
	}
	for _, h := range frames {
		C.rete_embed_delete(x.dpy, C.Window(h), x.protocols, x.deleteWin)
	}
	x.drain()
}

func packRows(src []byte, stride int, msb bool, width, height int, out []byte) bool {
	if width <= 0 || height <= 0 || stride < width*4 || len(src) < stride*(height-1)+width*4 || len(out) < width*height*4 {
		return false
	}
	order := C.int(0)
	if msb {
		order = 1
	}
	return C.rete_embed_rows((*C.uchar)(unsafe.Pointer(&src[0])), C.int(stride), order, C.int(width), C.int(height), (*C.uchar)(unsafe.Pointer(&out[0]))) != 0
}

func (v *View) Snapshot() *image.RGBA {
	if v == nil {
		return nil
	}
	if v.nest != nil {
		return nil
	}
	v.x.mu.Lock()
	defer v.x.mu.Unlock()
	size := v.rect.Size()
	if v.released || v.frame == 0 || !v.onScreen || size.X <= 0 || size.Y <= 0 {
		return nil
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	ok := C.rete_embed_grab(v.x.dpy, v.frame, C.int(size.X), C.int(size.Y), (*C.uchar)(unsafe.Pointer(&img.Pix[0]))) != 0
	v.x.drain()
	if !ok {
		return nil
	}
	return img
}

func (v *View) Release() {
	if v == nil {
		return
	}
	if v.nest != nil {
		v.nest.release()
		return
	}
	x := v.x
	x.mu.Lock()
	defer x.mu.Unlock()
	if v.released {
		return
	}
	v.released = true
	delete(x.views, v.container)
	if v.frame != 0 {
		C.XUnmapWindow(x.dpy, v.frame)
		C.XReparentWindow(x.dpy, v.frame, x.root, 0, 0)
		C.rete_embed_delete(x.dpy, v.frame, x.protocols, x.deleteWin)
		v.frame, v.mapped = 0, false
	}
	C.XDestroyWindow(x.dpy, v.container)
	C.XSync(x.dpy, C.False)
	x.drain()
}

func RemoteReady(bool, string, *View) (ready, known bool) { return false, false }
