//go:build windows

package embed

import (
	"context"
	"errors"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"rete/internal/browser/engine"
	"rete/pkg/debuglog"
	"rete/pkg/proc"

	"golang.org/x/sys/windows"
)

const Supported = true

const RevealAfterFrame = false

const HostClass = "ReteWebHost"

func (v *View) Env() []string { return nil }

func (v *View) Drawn() bool { return false }

func (v *View) AwaitWindow(context.Context, <-chan struct{}, time.Duration) error { return nil }

func HostPending(host Host) bool { return host.Handle == 0 }

func CanHost(_ engine.Kind, host Host) bool { return host.valid() }

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	procEnumWindows         = user32.NewProc("EnumWindows")
	procEnumChildWindows    = user32.NewProc("EnumChildWindows")
	procGetWindowThreadPID  = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procIsWindow            = user32.NewProc("IsWindow")
	procGetClassNameW       = user32.NewProc("GetClassNameW")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procGetWindow           = user32.NewProc("GetWindow")
	procSetParent           = user32.NewProc("SetParent")
	procGetWindowLongPtrW   = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW   = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetClassLongPtrW    = user32.NewProc("SetClassLongPtrW")
	procInvalidateRect      = user32.NewProc("InvalidateRect")
	procRedrawWindow        = user32.NewProc("RedrawWindow")
	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procCallWindowProcW     = user32.NewProc("CallWindowProcW")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procGetDpiForWindow     = user32.NewProc("GetDpiForWindow")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procSetFocus            = user32.NewProc("SetFocus")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procPrintWindow         = user32.NewProc("PrintWindow")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procGetStockObject      = gdi32.NewProc("GetStockObject")
	procGetDeviceCaps       = gdi32.NewProc("GetDeviceCaps")
	procGetAncestor         = user32.NewProc("GetAncestor")
	procFindWindowW         = user32.NewProc("FindWindowW")
	procFindWindowExW       = user32.NewProc("FindWindowExW")
	procGetClientRect       = user32.NewProc("GetClientRect")
	procClientToScreen      = user32.NewProc("ClientToScreen")
	procIsIconic            = user32.NewProc("IsIconic")
	procIsZoomed            = user32.NewProc("IsZoomed")
	procGetModuleHandleW    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	hostClassOnce           sync.Once
	hostClassName, _        = windows.UTF16PtrFromString(HostClass)
	hostClassErr            error
	enumMu                  sync.Mutex
	enumOut                 []uintptr
	enumTopCB                     = syscall.NewCallback(enumCollect)
	enumChildCB                   = syscall.NewCallback(enumCollect)
	errViewGone                   = errors.New("browser window is gone")
	browserWindowClasses          = map[string]bool{"Chrome_WidgetWin_1": true, "MozillaWindowClass": true}
	chromiumContentClass          = "Chrome_RenderWidgetHostHWND"
	maxFrameInset           int32 = 400
)

const (
	gwlStyle          = ^uintptr(15)
	gwlExStyle        = ^uintptr(19)
	gwlpHwndParent    = ^uintptr(7)
	gwlpWndProc       = ^uintptr(3)
	gclpHbrBackground = ^uintptr(9)
	gwOwner           = 4

	wsChild        = 0x40000000
	wsPopup        = 0x80000000
	wsVisible      = 0x10000000
	wsClipSiblings = 0x04000000
	wsClipChildren = 0x02000000
	wsCaption      = 0x00C00000
	wsSysMenu      = 0x00080000
	wsThickFrame   = 0x00040000
	wsMinimizeBox  = 0x00020000
	wsMaximizeBox  = 0x00010000
	wsMinimize     = 0x20000000
	wsMaximize     = 0x01000000

	wsExToolWindow = 0x00000080
	wsExAppWindow  = 0x00040000

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040
	swpHideWindow   = 0x0080

	swShowNoActivate = 4

	wmClose     = 0x0010
	wmDestroy   = 0x0002
	wmNCDestroy = 0x0082
	wmActivate  = 0x0006
	wmSetFocus  = 0x0007
	waActive    = 1

	pwRenderFullContent = 2
	blackBrush          = 4
)

type Rect struct{ Left, Top, Right, Bottom int32 }

func enumCollect(h, _ uintptr) uintptr {
	enumOut = append(enumOut, h)
	return 1
}

func topLevelWindows() []uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = enumOut[:0]
	_, _, _ = procEnumWindows.Call(enumTopCB, 0)
	return append([]uintptr(nil), enumOut...)
}

func childWindows(parent uintptr) []uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = enumOut[:0]
	_, _, _ = procEnumChildWindows.Call(parent, enumChildCB, 0)
	return append([]uintptr(nil), enumOut...)
}

func windowClass(h uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func WindowTitle(h uintptr) string {
	var buf [512]uint16
	n, _, _ := procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func windowPID(h uintptr) uint32 {
	var pid uint32
	_, _, _ = procGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func windowAlive(h uintptr) bool {
	if h == 0 {
		return false
	}
	r, _, _ := procIsWindow.Call(h)
	return r != 0
}

func WindowRectOf(h uintptr) (Rect, bool) {
	var r Rect
	ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r, ok != 0
}

func BrowserFrames(pid int, host uintptr) []uintptr {
	if pid <= 0 {
		return nil
	}
	return framesOf(proc.Tree(pid), host)
}

type FrameScan struct {
	Pid  int
	Host uintptr
	tree map[int]bool
	at   time.Time
}

func (s *FrameScan) Frames() []uintptr {
	if s.Pid <= 0 {
		return nil
	}
	if s.tree == nil || time.Since(s.at) > 400*time.Millisecond {
		s.tree, s.at = proc.Tree(s.Pid), time.Now()
	}
	return framesOf(s.tree, s.Host)
}

func FrameWidth(h uintptr) int {
	r, ok := WindowRectOf(h)
	if !ok {
		return 0
	}
	dpi := windowDPI(h)
	return int((int64(r.Right-r.Left)*96 + int64(dpi)/2) / int64(dpi))
}

var dpiProc = procGetDpiForWindow

func windowDPI(h uintptr) uintptr {
	if dpiProc.Find() == nil {
		if dpi, _, _ := dpiProc.Call(h); dpi != 0 {
			return dpi
		}
	}
	const logPixelsX = 88
	if dc, _, _ := procGetDC.Call(h); dc != 0 {
		dpi, _, _ := procGetDeviceCaps.Call(dc, logPixelsX)
		_, _, _ = procReleaseDC.Call(h, dc)
		if dpi != 0 {
			return dpi
		}
	}
	return 96
}

func FrameTopInset(h uintptr) (int, bool) {
	in, ok := frameInsets(h)
	if !ok {
		return 0, false
	}
	dpi := windowDPI(h)
	return int(int64(in.Top) * 96 / int64(dpi)), true
}

func framesOf(tree map[int]bool, host uintptr) []uintptr {
	var out []uintptr
	for _, h := range topLevelWindows() {
		if !tree[int(windowPID(h))] {
			continue
		}
		if !browserWindowClasses[windowClass(h)] {
			continue
		}
		if owner := FrameOwner(h); owner != 0 && owner != host {
			continue
		}
		style, _, _ := procGetWindowLongPtrW.Call(h, gwlStyle)
		ex, _, _ := procGetWindowLongPtrW.Call(h, gwlExStyle)
		if style&wsThickFrame == 0 || ex&wsExToolWindow != 0 {
			continue
		}
		out = append(out, h)
	}
	return out
}

func FrameOwner(h uintptr) uintptr {
	owner, _, _ := procGetWindow.Call(h, gwOwner)
	return owner
}

func ClaimFrame(h, host uintptr) {
	if host == 0 || FrameOwner(h) == host {
		return
	}
	_, _, _ = procSetWindowLongPtrW.Call(h, gwlpHwndParent, host)
}

func FrameShown(h uintptr) bool { return styleVisible(h) }

func FrameTitled(h uintptr) bool { return WindowTitle(h) != "" }

func OnDesktop(h uintptr) bool {
	const (
		smXVirtualScreen  = 76
		smYVirtualScreen  = 77
		smCXVirtualScreen = 78
		smCYVirtualScreen = 79
	)
	metric := func(i uintptr) int32 {
		v, _, _ := procGetSystemMetrics.Call(i)
		return int32(v)
	}
	r, ok := WindowRectOf(h)
	if !ok {
		return false
	}
	x, y := metric(smXVirtualScreen), metric(smYVirtualScreen)
	return r.Left < x+metric(smCXVirtualScreen) && r.Right > x && r.Top < y+metric(smCYVirtualScreen) && r.Bottom > y
}

func FrameSized(h uintptr) bool {
	r, ok := WindowRectOf(h)
	return ok && r.Right-r.Left >= 400 && r.Bottom-r.Top >= 300
}

func styleVisible(h uintptr) bool {
	style, _, _ := procGetWindowLongPtrW.Call(h, gwlStyle)
	return style&wsVisible != 0
}

func RegisterHostClass() error {
	hostClassOnce.Do(func() {
		type wndClassEx struct {
			Size       uint32
			Style      uint32
			WndProc    uintptr
			ClsExtra   int32
			WndExtra   int32
			Instance   uintptr
			Icon       uintptr
			Cursor     uintptr
			Background uintptr
			MenuName   *uint16
			ClassName  *uint16
			IconSm     uintptr
		}
		inst, _, _ := procGetModuleHandleW.Call(0)
		brush, _, _ := procGetStockObject.Call(blackBrush)
		wc := wndClassEx{
			WndProc:    procDefWindowProcW.Addr(),
			Instance:   inst,
			Background: brush,
			ClassName:  hostClassName,
		}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			hostClassErr = err
		}
	})
	return hostClassErr
}

type Host struct {
	Handle     uintptr
	Run        func(func())
	Wayland    bool
	Invalidate func()
	Parent     func() (string, func())
}

func (h Host) valid() bool { return h.Handle != 0 && h.Run != nil }

type View struct {
	Host      Host
	container uintptr
	lot       uintptr
	chromium  bool

	mu       sync.Mutex
	frames   map[uintptr]*viewFrame
	cur      *viewFrame
	rect     image.Rectangle
	visible  bool
	resting  bool
	onScreen bool
	wake     bool
	seed     Rect
	seeded   bool
	unseen   bool
	checked  time.Time
	released bool
	crop     int32
}

type viewFrame struct {
	hwnd      uintptr
	insets    Rect
	candidate Rect
	measured  time.Time
	sized     bool
}

type hostGuard struct {
	proc      uintptr
	destroyed bool
}

var (
	hostGuardMu   sync.Mutex
	hostGuards    = map[uintptr]*hostGuard{}
	hostGuardProc = syscall.NewCallback(guardedWindowProc)
)

func guardHost(host Host) {
	hostGuardMu.Lock()
	_, done := hostGuards[host.Handle]
	hostGuardMu.Unlock()
	if done {
		return
	}
	host.Run(func() {
		hostGuardMu.Lock()
		defer hostGuardMu.Unlock()
		if _, done := hostGuards[host.Handle]; done || !windowAlive(host.Handle) {
			return
		}
		proc, _, _ := procGetWindowLongPtrW.Call(host.Handle, gwlpWndProc)
		if proc == 0 || proc == hostGuardProc {
			return
		}
		hostGuards[host.Handle] = &hostGuard{proc: proc}
		_, _, _ = procSetWindowLongPtrW.Call(host.Handle, gwlpWndProc, hostGuardProc)
	})
}

func guardedWindowProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	hostGuardMu.Lock()
	g := hostGuards[hwnd]
	var proc uintptr
	destroyed := true
	if g != nil {
		proc, destroyed = g.proc, g.destroyed
		if destroyed && msg == wmNCDestroy {
			delete(hostGuards, hwnd)
		}
	}
	hostGuardMu.Unlock()
	if destroyed {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	r, _, _ := procCallWindowProcW.Call(proc, hwnd, msg, wparam, lparam)
	if msg == wmDestroy {
		hostGuardMu.Lock()
		g.destroyed = true
		hostGuardMu.Unlock()
	}
	return r
}

var initialViewSize = image.Pt(1280, 800)

func New(host Host, chromium bool) (*View, error) {
	if !host.valid() {
		return nil, errors.New("app window is not ready")
	}
	if err := RegisterHostClass(); err != nil {
		return nil, err
	}
	guardHost(host)
	v := &View{Host: host, chromium: chromium, frames: make(map[uintptr]*viewFrame), rect: image.Rectangle{Max: initialViewSize}}
	var failure error
	host.Run(func() {
		inst, _, _ := procGetModuleHandleW.Call(0)
		create := func() uintptr {
			c, _, err := procCreateWindowExW.Call(0,
				uintptr(unsafe.Pointer(hostClassName)), 0,
				wsChild|wsClipChildren|wsClipSiblings,
				0, 0, uintptr(initialViewSize.X), uintptr(initialViewSize.Y), host.Handle, 0, inst, 0)
			if c == 0 && failure == nil {
				failure = err
			}
			return c
		}
		v.container = create()
		if chromium {
			v.lot = create()
		}
	})
	if failure != nil {
		v.Release()
		return nil, failure
	}
	return v, nil
}

func (v *View) adopt(child, parent uintptr, hide bool) (unseen bool) {
	v.Host.Run(func() {
		style, _, _ := procGetWindowLongPtrW.Call(child, gwlStyle)
		unseen = style&wsVisible == 0 || !OnDesktop(child)
		minimized := style&wsMinimize != 0
		if !v.chromium {
			sendTimeout(child, wmActivate, waActive)
			sendTimeout(child, wmSetFocus, 0)
		}
		if hide {
			_, _, _ = procSetWindowPos.Call(child, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		}
		_, _, _ = procSetParent.Call(child, parent)
		const gaParent = 1
		if now, _, _ := procGetAncestor.Call(child, gaParent); now != parent {
			debuglog.Print("a browser window (", hexID(child), ") could not be moved into the application window")
		}
		style, _, _ = procGetWindowLongPtrW.Call(child, gwlStyle)
		style &^= wsPopup | wsCaption | wsThickFrame | wsSysMenu | wsMinimizeBox | wsMaximizeBox
		style |= wsChild | wsClipChildren | wsClipSiblings
		_, _, _ = procSetWindowLongPtrW.Call(child, gwlStyle, style)
		ex, _, _ := procGetWindowLongPtrW.Call(child, gwlExStyle)
		_, _, _ = procSetWindowLongPtrW.Call(child, gwlExStyle, ex&^wsExAppWindow)
		if minimized && !hide {
			_, _, _ = procShowWindow.Call(child, swShowNoActivate)
		}
		_, _, _ = procSetWindowPos.Call(child, 0, 0, 0, uintptr(initialViewSize.X), uintptr(initialViewSize.Y),
			swpFrameChanged|swpNoZOrder|swpNoActivate)
	})
	return unseen
}

func (v *View) Attach(child uintptr) (unseen bool) {
	f := v.register(child)
	if f == nil {
		return false
	}
	unseen = v.adopt(child, v.container, false)
	if v.chromium {
		_, _, _ = procPostMessageW.Call(child, wmActivate, waActive, 0)
	}
	v.mu.Lock()
	v.unseen = unseen
	v.cur = f
	if !v.onScreen {
		v.wake = true
	}
	v.mu.Unlock()
	return unseen
}

func (v *View) register(child uintptr) *viewFrame {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.released || child == 0 || v.frames[child] != nil {
		return nil
	}
	f := &viewFrame{hwnd: child, sized: !v.chromium}
	if v.seeded {
		f.insets, f.sized = v.seed, true
	}
	v.frames[child] = f
	return f
}

func (v *View) Add(child uintptr) bool {
	if v.register(child) == nil {
		return false
	}
	v.adopt(child, v.container, true)
	return true
}

func (v *View) Park(child uintptr) (unseen bool) {
	v.mu.Lock()
	lot, released := v.lot, v.released
	v.mu.Unlock()
	if released || lot == 0 || child == 0 {
		return false
	}
	unseen = v.adopt(child, lot, false)
	v.mu.Lock()
	v.unseen = unseen
	v.mu.Unlock()
	return unseen
}

func (v *View) Show(child uintptr) bool {
	v.mu.Lock()
	f := v.frames[child]
	if v.released || f == nil {
		v.mu.Unlock()
		return false
	}
	prev := v.cur
	v.cur = f
	v.checked = time.Time{}
	r, in := v.rect, f.insets
	showFlag := uintptr(swpShowWindow)
	if v.resting && f.sized {
		showFlag = 0
	}
	if !v.onScreen {
		v.wake = true
	}
	v.mu.Unlock()
	w, h := int32(max(r.Dx(), 1)), int32(max(r.Dy(), 1))
	v.Host.Run(func() {
		_, _, _ = procSetWindowPos.Call(child, 0,
			uintptr(-in.Left), uintptr(-in.Top), uintptr(w+in.Left+in.Right), uintptr(h+in.Top+in.Bottom),
			showFlag|swpNoActivate)
		if prev != nil && prev != f && windowAlive(prev.hwnd) {
			_, _, _ = procSetWindowPos.Call(prev.hwnd, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		}
		_, _, _ = procPostMessageW.Call(child, wmActivate, waActive, 0)
	})
	return true
}

func (v *View) Drop(child uintptr) {
	v.mu.Lock()
	if f := v.frames[child]; f != nil {
		delete(v.frames, child)
		if v.cur == f {
			v.cur = nil
		}
	}
	v.mu.Unlock()
}

func (v *View) CaughtUnseen() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.unseen
}

func sendTimeout(h uintptr, msg, wparam uintptr) {
	const smtoAbortIfHung = 0x0002
	var result uintptr
	_, _, _ = procSendMessageTimeoutW.Call(h, msg, wparam, 0, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&result)))
}

func (v *View) PopupOrigin() (left, top int) {
	r, ok := WindowRectOf(v.Host.Handle)
	if !ok {
		return 120, 120
	}
	scale := float64(windowDPI(v.Host.Handle)) / 96
	return int(float64(r.Left)/scale) + 80, int(float64(r.Top)/scale) + 80
}

func (v *View) Window() uintptr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.cur == nil {
		return 0
	}
	return v.cur.hwnd
}

func (v *View) Alive() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	released, cur, multi := v.released, v.cur, v.chromium
	v.mu.Unlock()
	if released {
		return false
	}
	if multi {
		return true
	}
	return cur != nil && windowAlive(cur.hwnd)
}

func (v *View) Ready() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return !v.released && v.cur != nil && v.cur.sized
}

func (v *View) Visible() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.visible && v.cur != nil && v.cur.sized && !v.released
}

func (v *View) SetBounds(r image.Rectangle) {
	if v == nil {
		return
	}
	v.mu.Lock()
	if v.released || v.cur == nil {
		v.rect = r
		v.mu.Unlock()
		return
	}
	changed := r != v.rect
	v.rect = r
	if v.remeasureLocked() {
		changed = true
	}
	var strays []uintptr
	if !changed {
		changed, strays = v.misplacedLocked()
	}
	v.mu.Unlock()
	if len(strays) > 0 {
		v.Host.Run(func() {
			for _, h := range strays {
				_, _, _ = procSetWindowPos.Call(h, 0, 0, 0, 0, 0,
					swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
			}
		})
	}
	if changed {
		v.apply()
	}
}

func (v *View) SetVisible(on bool) {
	if v == nil {
		return
	}
	v.mu.Lock()
	if v.released || (v.visible == on && !(on && v.resting)) {
		v.mu.Unlock()
		return
	}
	v.visible = on
	if on {
		v.resting = false
	}
	v.mu.Unlock()
	v.apply()
}

func (v *View) Rest() {
	if v == nil {
		return
	}
	v.mu.Lock()
	if v.released || v.resting {
		v.mu.Unlock()
		return
	}
	v.visible, v.resting, v.wake = false, true, true
	var child uintptr
	if v.cur != nil && v.cur.sized {
		child = v.cur.hwnd
	}
	v.mu.Unlock()
	v.apply()
	if child != 0 {
		v.Host.Run(func() {
			_, _, _ = procSetWindowPos.Call(child, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		})
	}
}

func frameInsets(frame uintptr) (Rect, bool) {
	win, ok := WindowRectOf(frame)
	if !ok {
		return Rect{}, false
	}
	var content Rect
	found := false
	for _, c := range childWindows(frame) {
		if windowClass(c) != chromiumContentClass || !styleVisible(c) {
			continue
		}
		r, ok := WindowRectOf(c)
		if !ok || r.Right <= r.Left || r.Bottom <= r.Top {
			continue
		}
		if !found {
			content, found = r, true
			continue
		}
		content.Left = min(content.Left, r.Left)
		content.Top = min(content.Top, r.Top)
		content.Right = max(content.Right, r.Right)
		content.Bottom = max(content.Bottom, r.Bottom)
	}
	if !found {
		return Rect{}, false
	}
	in := Rect{
		Left:   content.Left - win.Left,
		Top:    content.Top - win.Top,
		Right:  win.Right - content.Right,
		Bottom: win.Bottom - content.Bottom,
	}
	for _, d := range []int32{in.Left, in.Top, in.Right, in.Bottom} {
		if d < 0 || d > maxFrameInset {
			return Rect{}, false
		}
	}
	return in, true
}

func (v *View) remeasureLocked() bool {
	f := v.cur
	if !v.chromium || time.Since(f.measured) < 120*time.Millisecond {
		return false
	}
	f.measured = time.Now()
	in, ok := frameInsets(f.hwnd)
	if !ok {
		return false
	}
	if in != f.candidate {
		f.candidate = in
		f.measured = time.Time{}
		return false
	}
	v.seed, v.seeded = in, true
	if in == f.insets && f.sized {
		return false
	}
	f.insets = in
	f.sized = true
	return true
}

func (v *View) misplacedLocked() (moved bool, strays []uintptr) {
	if time.Since(v.checked) < 120*time.Millisecond {
		return false, nil
	}
	v.checked = time.Now()
	for h, f := range v.frames {
		if (f != v.cur || v.resting) && styleVisible(h) {
			strays = append(strays, h)
		}
	}
	win, ok := WindowRectOf(v.cur.hwnd)
	box, ok2 := WindowRectOf(v.container)
	if !ok || !ok2 {
		return false, strays
	}
	w, h := int32(max(v.rect.Dx(), 1)), int32(max(v.rect.Dy(), 1))
	in := v.cur.insets
	want := Rect{
		Left:   box.Left - in.Left,
		Top:    box.Top - in.Top,
		Right:  box.Left + w + in.Right,
		Bottom: box.Top + h + in.Bottom,
	}
	return win != want, strays
}

func (v *View) apply() {
	v.mu.Lock()
	r := v.rect
	var child uintptr
	var in Rect
	sized := false
	if v.cur != nil {
		child, in, sized = v.cur.hwnd, v.cur.insets, v.cur.sized
	}
	container := v.container
	w, h := r.Dx(), r.Dy()
	visible := v.visible && sized && child != 0 && w > 0 && h > 0
	wake := visible && v.wake
	if visible {
		v.wake = false
	}
	v.onScreen = visible
	v.mu.Unlock()
	if w <= 0 || h <= 0 {
		w, h = 1, 1
	}
	const (
		rdwInvalidate  = 0x0001
		rdwErase       = 0x0004
		rdwAllChildren = 0x0080
		rdwFrame       = 0x0400
	)
	v.Host.Run(func() {
		place := func(flags uintptr) {
			if child != 0 {
				_, _, _ = procSetWindowPos.Call(child, 0,
					uintptr(-in.Left), uintptr(-in.Top),
					uintptr(int32(w)+in.Left+in.Right), uintptr(int32(h)+in.Top+in.Bottom),
					flags|swpNoZOrder|swpNoActivate)
			}
		}
		box := func(flags uintptr) {
			_, _, _ = procSetWindowPos.Call(container, 0,
				uintptr(int32(r.Min.X)), uintptr(int32(r.Min.Y)), uintptr(w), uintptr(h), flags|swpNoZOrder|swpNoActivate)
		}
		if !visible {
			place(0)
			box(swpHideWindow)
			return
		}
		box(swpShowWindow)
		if wake && child != 0 {
			_, _, _ = procSetWindowPos.Call(child, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		}
		place(swpShowWindow)
		if wake && child != 0 {
			_, _, _ = procRedrawWindow.Call(child, 0, 0, rdwInvalidate|rdwErase|rdwAllChildren|rdwFrame)
			_, _, _ = procPostMessageW.Call(child, wmActivate, waActive, 0)
		}
	})
}

var (
	backdropMu    sync.Mutex
	backdropColor = color.NRGBA{A: 255}
	backdropBrush uintptr
)

func (v *View) SetBackground(c color.NRGBA) {
	if v == nil {
		return
	}
	c.A = 255
	backdropMu.Lock()
	same := c == backdropColor
	backdropMu.Unlock()
	if same {
		return
	}
	v.mu.Lock()
	released, container := v.released, v.container
	v.mu.Unlock()
	if released || container == 0 {
		return
	}
	v.Host.Run(func() { applyBackdrop(container, c) })
}

func applyBackdrop(container uintptr, c color.NRGBA) {
	backdropMu.Lock()
	defer backdropMu.Unlock()
	brush, _, _ := procCreateSolidBrush.Call(uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16)
	if brush == 0 {
		return
	}
	if prev, _, _ := procSetClassLongPtrW.Call(container, gclpHbrBackground, brush); prev == 0 {
		_, _, _ = procDeleteObject.Call(brush)
		return
	}
	if backdropBrush != 0 {
		_, _, _ = procDeleteObject.Call(backdropBrush)
	}
	backdropBrush, backdropColor = brush, c
	_, _, _ = procInvalidateRect.Call(container, 0, 1)
}

func (v *View) Focus() {
	if v == nil {
		return
	}
	child := v.Window()
	if !windowAlive(child) {
		return
	}
	v.Host.Run(func() { _, _, _ = procSetFocus.Call(child) })
}

func (v *View) BrowserTitle(pid int) string {
	var h uintptr
	if v != nil {
		h = v.Window()
	}
	if h == 0 {
		if frames := BrowserFrames(pid, 0); len(frames) > 0 {
			h = frames[0]
		}
	}
	if !windowAlive(h) {
		return ""
	}
	return WindowTitle(h)
}

func (v *View) CloseBrowser(pid int) {
	var host uintptr
	var frames []uintptr
	if v != nil {
		host = v.Host.Handle
		if h := v.Window(); h != 0 {
			frames = append(frames, h)
		}
	}
	frames = append(frames, BrowserFrames(pid, host)...)
	for _, h := range frames {
		if windowAlive(h) {
			_, _, _ = procPostMessageW.Call(h, wmClose, 0, 0)
		}
	}
}

func (v *View) Recheck() {
	if v == nil {
		return
	}
	v.mu.Lock()
	r := v.rect
	var child uintptr
	changed := false
	if v.cur != nil && !v.chromium && !v.released {
		child = v.cur.hwnd
		if in, ok := clientInsets(child); ok {
			in.Top = max(in.Top, v.crop)
			if in != v.cur.insets {
				v.cur.insets, changed = in, true
			}
		}
	}
	v.mu.Unlock()
	if child != 0 {
		iconic, _, _ := procIsIconic.Call(child)
		zoomed, _, _ := procIsZoomed.Call(child)
		if iconic != 0 || zoomed != 0 {
			const swShowNoActivate = 4
			v.Host.Run(func() { _, _, _ = procShowWindow.Call(child, swShowNoActivate) })
			changed = true
		}
	}
	if changed {
		v.apply()
		return
	}
	v.SetBounds(r)
}

func (v *View) Unhover() {
	v.mu.Lock()
	var child uintptr
	if v.cur != nil && !v.released && v.crop > 0 {
		child = v.cur.hwnd
	}
	container := v.container
	v.mu.Unlock()
	if child == 0 {
		return
	}
	var pt [2]int32
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return
	}
	inside := func(r Rect) bool {
		return pt[0] >= r.Left && pt[0] < r.Right && pt[1] >= r.Top && pt[1] < r.Bottom
	}
	win, ok := WindowRectOf(child)
	box, ok2 := WindowRectOf(container)
	if ok && ok2 && inside(win) && !inside(box) {
		const wmMouseLeave = 0x02A3
		_, _, _ = procPostMessageW.Call(child, wmMouseLeave, 0, 0)
	}
}

func (v *View) SetCrop(px int32) {
	v.mu.Lock()
	v.crop = px
	v.mu.Unlock()
}

func clientInsets(h uintptr) (Rect, bool) {
	win, ok := WindowRectOf(h)
	if !ok {
		return Rect{}, false
	}
	var client Rect
	if r, _, _ := procGetClientRect.Call(h, uintptr(unsafe.Pointer(&client))); r == 0 {
		return Rect{}, false
	}
	var origin [2]int32
	if r, _, _ := procClientToScreen.Call(h, uintptr(unsafe.Pointer(&origin))); r == 0 {
		return Rect{}, false
	}
	in := Rect{
		Left:   origin[0] - win.Left,
		Top:    origin[1] - win.Top,
		Right:  win.Right - (origin[0] + client.Right),
		Bottom: win.Bottom - (origin[1] + client.Bottom),
	}
	for _, d := range []int32{in.Left, in.Top, in.Right, in.Bottom} {
		if d < 0 || d > maxFrameInset {
			return Rect{}, false
		}
	}
	return in, true
}

func RemoteReady(chromium bool, dir string, v *View) (ready, known bool) {
	if chromium {
		const hwndMessage = ^uintptr(2)
		class, err := windows.UTF16PtrFromString("Chrome_MessageWindow")
		if err != nil {
			return false, false
		}
		var h uintptr
		for {
			h, _, _ = procFindWindowExW.Call(hwndMessage, h, uintptr(unsafe.Pointer(class)), 0)
			if h == 0 {
				return false, true
			}
			if strings.EqualFold(filepath.Clean(WindowTitle(h)), filepath.Clean(dir)) {
				return true, true
			}
		}
	}
	class, err := windows.UTF16PtrFromString("Mozilla_firefox_" + dir + "_RemoteWindow")
	if err != nil {
		return false, false
	}
	h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	if h == 0 {
		return false, true
	}
	if v == nil {
		return true, true
	}
	if f := v.Window(); f != 0 {
		return windowPID(h) == windowPID(f), true
	}
	return false, true
}

func (v *View) KeepActive() {
	if v == nil || v.chromium {
		return
	}
	child := v.Window()
	if !windowAlive(child) {
		return
	}
	v.Host.Run(func() {
		sendTimeout(child, wmActivate, waActive)
		sendTimeout(child, wmSetFocus, 0)
	})
}

func (v *View) Snapshot() *image.RGBA {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	var in Rect
	var child uintptr
	if v.cur != nil && !v.released {
		in, child = v.cur.insets, v.cur.hwnd
	}
	size := v.rect.Size()
	v.mu.Unlock()
	if !windowAlive(child) || size.X <= 0 || size.Y <= 0 {
		return nil
	}
	var img *image.RGBA
	v.Host.Run(func() { img = capture(child, size, in) })
	return img
}

func capture(child uintptr, size image.Point, in Rect) *image.RGBA {
	fullW, fullH := size.X+int(in.Left+in.Right), size.Y+int(in.Top+in.Bottom)
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil
	}
	defer func() { _, _, _ = procReleaseDC.Call(0, screen) }()
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	if mem == 0 {
		return nil
	}
	defer func() { _, _, _ = procDeleteDC.Call(mem) }()
	type bitmapInfoHeader struct {
		Size          uint32
		Width, Height int32
		Planes        uint16
		BitCount      uint16
		Compression   uint32
		SizeImage     uint32
		XPels, YPels  int32
		ClrUsed       uint32
		ClrImportant  uint32
	}
	bi := bitmapInfoHeader{Size: 40, Width: int32(fullW), Height: -int32(fullH), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return nil
	}
	defer func() { _, _, _ = procDeleteObject.Call(bmp) }()
	old, _, _ := procSelectObject.Call(mem, bmp)
	ok, _, _ := procPrintWindow.Call(child, mem, pwRenderFullContent)
	_, _, _ = procSelectObject.Call(mem, old)
	if ok == 0 {
		return nil
	}
	src := unsafe.Slice((*byte)(bits), fullW*fullH*4)
	img := image.NewRGBA(image.Rect(0, 0, size.X, size.Y))
	blank := true
	for y := 0; y < size.Y; y++ {
		row := src[((y+int(in.Top))*fullW+int(in.Left))*4:]
		dst := img.Pix[y*img.Stride:]
		for x := 0; x < size.X; x++ {
			b, g, r := row[x*4], row[x*4+1], row[x*4+2]
			if blank && (b|g|r) != 0 {
				blank = false
			}
			dst[x*4], dst[x*4+1], dst[x*4+2], dst[x*4+3] = r, g, b, 0xff
		}
	}
	if blank {
		return nil
	}
	return img
}

func (v *View) Release() {
	if v == nil {
		return
	}
	v.mu.Lock()
	if v.released {
		v.mu.Unlock()
		return
	}
	v.released = true
	frames := make([]uintptr, 0, len(v.frames))
	for h := range v.frames {
		frames = append(frames, h)
	}
	v.cur = nil
	container, lot := v.container, v.lot
	v.mu.Unlock()
	for _, h := range frames {
		if windowAlive(h) {
			_, _, _ = procPostMessageW.Call(h, wmClose, 0, 0)
		}
	}
	v.Host.Run(func() {
		for _, c := range []uintptr{container, lot} {
			if c != 0 {
				_, _, _ = procDestroyWindow.Call(c)
			}
		}
	})
}
