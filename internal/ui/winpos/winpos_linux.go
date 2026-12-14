//go:build linux && !nox11

package winpos

/*
#cgo pkg-config: x11
#include <X11/Xlib.h>
*/
import "C"

import (
	"unsafe"

	"rete/internal/browser/embed"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
)

var x11Display unsafe.Pointer

var (
	waylandHost   bool
	waylandParent func() (string, func())
)

var keyboardTap = app.WaylandKeyboardTap{
	Keymap:    embed.NestedKeymap,
	Key:       nestedKey,
	Modifiers: embed.NestedModifiers,
}

func nestedKey(code uint32, pressed bool, name key.Name, mods key.Modifiers) bool {
	if mods == key.ModShortcut {
		switch name {
		case "T", "N", "L", "R", "W", "F":
			return false
		}
	}
	return embed.NestedKey(code, pressed)
}

func Wayland() bool { return waylandHost }

func Parent() func() (string, func()) { return waylandParent }

func HandleFromEvent(e event.Event) (uintptr, bool) {
	if we, ok := e.(app.WaylandViewEvent); ok {
		waylandHost = we.Valid()
		if waylandHost {
			waylandParent = we.PortalHandle
			we.TapKeyboard(&keyboardTap)
		}
		return 0, false
	}
	ve, ok := e.(app.X11ViewEvent)
	if !ok {
		return 0, false
	}
	if ve.Display == nil || ve.Window == 0 {
		x11Display = nil
		return 0, false
	}
	x11Display = ve.Display
	return ve.Window, true
}

func Visible(uintptr) bool { return true }

func Minimized(uintptr) bool { return false }

func x11OnScreen(dpy *C.Display, x, y, w, h int) bool {
	screen := C.XDefaultScreen(dpy)
	sw := int(C.XDisplayWidth(dpy, screen))
	sh := int(C.XDisplayHeight(dpy, screen))
	const margin = 48
	return x+w > margin && y+h > margin && x < sw-margin && y < sh-margin && y > -margin
}

func x11Geometry(win uintptr) (dpy *C.Display, x, y, w, h int, ok bool) {
	if x11Display == nil || win == 0 {
		return nil, 0, 0, 0, 0, false
	}
	dpy = (*C.Display)(x11Display)
	var attrs C.XWindowAttributes
	if C.XGetWindowAttributes(dpy, C.Window(win), &attrs) == 0 || attrs.map_state != C.IsViewable {
		return nil, 0, 0, 0, 0, false
	}
	var cx, cy C.int
	var child C.Window
	if C.XTranslateCoordinates(dpy, C.Window(win), attrs.root, 0, 0, &cx, &cy, &child) == 0 {
		return nil, 0, 0, 0, 0, false
	}
	return dpy, int(cx), int(cy), int(attrs.width), int(attrs.height), true
}

func Position(win uintptr) (int, int, bool) {
	dpy, x, y, w, h, ok := x11Geometry(win)
	if !ok || !x11OnScreen(dpy, x, y, w, h) {
		return 0, 0, false
	}
	return x, y, true
}

func MoveTo(win uintptr, x, y int) bool {
	dpy, _, _, w, h, ok := x11Geometry(win)
	if !ok || !x11OnScreen(dpy, x, y, w, h) {
		return false
	}
	C.XMoveWindow(dpy, C.Window(win), C.int(x), C.int(y))
	C.XFlush(dpy)
	return true
}
