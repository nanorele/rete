//go:build windows

package browser

import (
	"context"
	"errors"
	"image"
	"image/color"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// EmbedSupported reports whether browser windows can be hosted inside the app
// window on this platform.
const EmbedSupported = true

const RevealAfterFrame = false

func (v *View) env() []string { return nil }

func (v *View) drawn() bool { return false }

func (v *View) awaitWindow(context.Context, <-chan struct{}) error { return nil }

func HostPending(host NativeHost) bool { return host.Handle == 0 }

func canHost(_ EngineKind, host NativeHost) bool { return host.valid() }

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
	procGetModuleHandleW    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	hostClassOnce           sync.Once
	hostClassName, _        = windows.UTF16PtrFromString("ReteWebHost")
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

type winRect struct{ Left, Top, Right, Bottom int32 }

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

func windowTitle(h uintptr) string {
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

func windowRectOf(h uintptr) (winRect, bool) {
	var r winRect
	ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r, ok != 0
}

// processTree returns root and every process descended from it.
func processTree(root uint32) map[uint32]bool {
	out := map[uint32]bool{root: true}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	parents := make(map[uint32]uint32)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		parents[pe.ProcessID] = pe.ParentProcessID
	}
	for changed := true; changed; {
		changed = false
		for pid, ppid := range parents {
			if !out[pid] && out[ppid] {
				out[pid] = true
				changed = true
			}
		}
	}
	return out
}

// browserFrames lists the browser frames of the process tree rooted at pid,
// including the ones that exist but have not been shown yet. Menus, tooltips
// and other popups owned by a browser window are skipped; a frame that was
// made an owned window of host by claimFrame still counts.
func browserFrames(pid int, host uintptr) []uintptr {
	if pid <= 0 {
		return nil
	}
	return framesOf(processTree(uint32(pid)), host)
}

// frameScan lists the frames of a browser over and over without walking the
// process list each time: the processes that own windows rarely change.
type frameScan struct {
	pid  int
	host uintptr
	tree map[uint32]bool
	at   time.Time
}

func (s *frameScan) frames() []uintptr {
	if s.pid <= 0 {
		return nil
	}
	if s.tree == nil || time.Since(s.at) > 400*time.Millisecond {
		s.tree, s.at = processTree(uint32(s.pid)), time.Now()
	}
	return framesOf(s.tree, s.host)
}

// frameWidth is the width of a frame in the density-independent units the
// browser measures its windows in.
func frameWidth(h uintptr) int {
	r, ok := windowRectOf(h)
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

// frameTopInset is how far below the top of a Chromium frame the page starts,
// in density-independent units: the height of whatever the browser draws
// above the page.
func frameTopInset(h uintptr) (int, bool) {
	in, ok := frameInsets(h)
	if !ok {
		return 0, false
	}
	dpi := windowDPI(h)
	return int(int64(in.Top) * 96 / int64(dpi)), true
}

func framesOf(tree map[uint32]bool, host uintptr) []uintptr {
	var out []uintptr
	for _, h := range topLevelWindows() {
		if !tree[windowPID(h)] {
			continue
		}
		if !browserWindowClasses[windowClass(h)] {
			continue
		}
		if owner := frameOwner(h); owner != 0 && owner != host {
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

func frameOwner(h uintptr) uintptr {
	owner, _, _ := procGetWindow.Call(h, gwOwner)
	return owner
}

// claimFrame makes a browser frame an owned window of the application window.
// An owned window has no button in the taskbar and no entry in the window
// switcher, so the frame does not show up there during the moment between
// the browser showing it, off-screen, and the view taking it over. Unlike a
// change of style or parent this needs nothing from the browser's own thread,
// which is busy setting the window up, so it takes effect at once.
func claimFrame(h, host uintptr) {
	if host == 0 || frameOwner(h) == host {
		return
	}
	_, _, _ = procSetWindowLongPtrW.Call(h, gwlpHwndParent, host)
}

// frameShown reports whether the browser has shown the frame, in whatever
// state.
func frameShown(h uintptr) bool { return styleVisible(h) }

// onDesktop reports whether any part of a window lies inside the desktop,
// that is, the area covered by the monitors.
func onDesktop(h uintptr) bool {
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
	r, ok := windowRectOf(h)
	if !ok {
		return false
	}
	x, y := metric(smXVirtualScreen), metric(smYVirtualScreen)
	return r.Left < x+metric(smCXVirtualScreen) && r.Right > x && r.Top < y+metric(smCYVirtualScreen) && r.Bottom > y
}

// frameSized reports whether the browser has given the frame the size of a
// real window. Firefox creates its window as a small stub long before the
// window is set up and resizes it once it is.
func frameSized(h uintptr) bool {
	r, ok := windowRectOf(h)
	return ok && r.Right-r.Left >= 400 && r.Bottom-r.Top >= 300
}

func styleVisible(h uintptr) bool {
	style, _, _ := procGetWindowLongPtrW.Call(h, gwlStyle)
	return style&wsVisible != 0
}

func registerHostClass() error {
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

// NativeHost is the app window browser views are hosted in. Run executes a
// function on the thread that owns the window.
type NativeHost struct {
	Handle     uintptr
	Run        func(func())
	Wayland    bool
	Invalidate func()
	Parent     func() (string, func())
}

func (h NativeHost) valid() bool { return h.Handle != 0 && h.Run != nil }

// View is where the windows of one browser live inside the app window. The
// browser frame (title bar, toolbars) is clipped away by an intermediate
// container so only the page is visible.
//
// A browser with one window for all its tabs (Firefox) has a single frame in
// the view. Chromium has a window per page: each is a frame of the view, and
// one of them is shown at a time. Windows the browser needs but nobody should
// ever see are parked in a second container that is never displayed.
//
// The containers are created before the browser is launched, and a browser
// window is moved into one before it is displayed anywhere. It therefore
// never appears on the desktop or in the taskbar on its own.
type View struct {
	host      NativeHost
	container uintptr
	lot       uintptr
	chromium  bool

	mu      sync.Mutex
	frames  map[uintptr]*viewFrame
	cur     *viewFrame
	rect    image.Rectangle
	visible bool
	resting bool
	// onScreen is whether the container is currently shown; wake is set
	// when the window on display has to be told that it is on display.
	onScreen bool
	wake     bool
	seed     winRect
	seeded   bool
	unseen   bool
	checked  time.Time
	released bool
}

// viewFrame is one browser window hosted in a view.
type viewFrame struct {
	hwnd      uintptr
	insets    winRect
	candidate winRect
	measured  time.Time
	sized     bool
}

// hostGuard remembers the window procedure of an application window that
// hosts browser views.
type hostGuard struct {
	proc      uintptr
	destroyed bool
}

var (
	hostGuardMu   sync.Mutex
	hostGuards    = map[uintptr]*hostGuard{}
	hostGuardProc = syscall.NewCallback(guardedWindowProc)
)

// guardHost puts a thin window procedure in front of the application
// window's own.
//
// A window that hosts browser windows keeps receiving messages after its
// WM_DESTROY: the browser's windows inside it, and the popups they own (a
// permission prompt, a menu), are torn down only then, and that reorders the
// window they belong to. The UI toolkit has let go of the window by that
// point and crashes on such a message, so they are answered here instead of
// being passed on.
func guardHost(host NativeHost) {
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

// initialViewSize is the size a browser window is given until the page area
// is known, so the browser lays its content out and its frame can be measured.
var initialViewSize = image.Pt(1280, 800)

// newView creates the hidden containers browser windows will be moved into.
func newView(host NativeHost, chromium bool) (*View, error) {
	if !host.valid() {
		return nil, errors.New("app window is not ready")
	}
	if err := registerHostClass(); err != nil {
		return nil, err
	}
	guardHost(host)
	v := &View{host: host, chromium: chromium, frames: make(map[uintptr]*viewFrame), rect: image.Rectangle{Max: initialViewSize}}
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

// adopt moves a browser window into one of the containers and makes it a
// plain child window: no caption, no border, no taskbar button. It reports
// whether the window was still unseen, that is, hidden or outside the desktop.
//
// A window that is going to wait its turn is hidden before it is moved, so it
// cannot cover the page that is on screen.
func (v *View) adopt(child, parent uintptr, hide bool) (unseen bool) {
	v.host.Run(func() {
		style, _, _ := procGetWindowLongPtrW.Call(child, gwlStyle)
		unseen = style&wsVisible == 0 || !onDesktop(child)
		minimized := style&wsMinimize != 0
		// Windows only activates top-level windows, and this one is about to
		// stop being one. A browser that believes its window is inactive
		// holds back focus-dependent work: Firefox waits forever before it
		// selects a tab. Firefox also resolves activation through the
		// top-level window, which will be the application's from here on, so
		// it has to be told while the window still is its own. Nothing will
		// ever tell it otherwise afterwards.
		if !v.chromium {
			sendTimeout(child, wmActivate, waActive)
			sendTimeout(child, wmSetFocus, 0)
		}
		if hide {
			_, _, _ = procSetWindowPos.Call(child, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		}
		// The container is hidden, or the window is: from here on nothing of
		// it can be displayed, whatever the browser does to it next.
		_, _, _ = procSetParent.Call(child, parent)
		const gaParent = 1
		if now, _, _ := procGetAncestor.Call(child, gaParent); now != parent {
			Logf("a browser window (%#x) could not be moved into the application window", child)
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

// attach moves the window of a single-window browser into the view and makes
// it the frame on display. It reports whether the window was still invisible,
// that is, whether it was caught before anybody could see it.
func (v *View) attach(child uintptr) (unseen bool) {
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
	v.mu.Unlock()
	return unseen
}

func (v *View) register(child uintptr) *viewFrame {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.released || child == 0 || v.frames[child] != nil {
		return nil
	}
	// Only Chromium draws a frame inside its window that has to be measured.
	// All its page windows are alike, so a new one starts from what was
	// measured on the others.
	f := &viewFrame{hwnd: child, sized: !v.chromium}
	if v.seeded {
		f.insets, f.sized = v.seed, true
	}
	v.frames[child] = f
	return f
}

// add moves a page window into the view without showing it; show brings it
// to the front.
func (v *View) add(child uintptr) bool {
	if v.register(child) == nil {
		return false
	}
	v.adopt(child, v.container, true)
	return true
}

// park moves a window nobody should ever see out of the way for good. It
// reports whether the window was still unseen.
func (v *View) park(child uintptr) (unseen bool) {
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

// show makes a window added earlier the one on display.
func (v *View) show(child uintptr) bool {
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
	// A view at rest keeps its windows hidden; the one chosen now is shown
	// when the view is.
	showFlag := uintptr(swpShowWindow)
	if v.resting && f.sized {
		// A window whose frame is still to be measured is shown all the
		// same: hidden, it has nothing to be measured by, and it would
		// never get on display. The container keeps it out of sight.
		showFlag = 0
	}
	if !v.onScreen {
		// Shown inside a container that is hidden, the browser takes its
		// window for hidden and is not told when the container appears.
		v.wake = true
	}
	v.mu.Unlock()
	w, h := int32(max(r.Dx(), 1)), int32(max(r.Dy(), 1))
	v.host.Run(func() {
		// The new page is put in place above the old one before the old one
		// is hidden, so the background never shows through in between.
		_, _, _ = procSetWindowPos.Call(child, 0,
			uintptr(-in.Left), uintptr(-in.Top), uintptr(w+in.Left+in.Right), uintptr(h+in.Top+in.Bottom),
			showFlag|swpNoActivate)
		if prev != nil && prev != f && windowAlive(prev.hwnd) {
			_, _, _ = procSetWindowPos.Call(prev.hwnd, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		}
		// A child window is never activated by Windows; a browser that
		// thinks its window inactive draws it as such and holds back focus.
		_, _, _ = procPostMessageW.Call(child, wmActivate, waActive, 0)
	})
	return true
}

// drop forgets a window the browser closed.
func (v *View) drop(child uintptr) {
	v.mu.Lock()
	if f := v.frames[child]; f != nil {
		delete(v.frames, child)
		if v.cur == f {
			v.cur = nil
		}
	}
	v.mu.Unlock()
}

// caughtUnseen reports whether the browser window was taken over before any
// part of it was displayed on the desktop.
func (v *View) caughtUnseen() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.unseen
}

// sendTimeout delivers a message to a window of another process and waits for
// it to be handled, but not forever.
func sendTimeout(h uintptr, msg, wparam uintptr) {
	const smtoAbortIfHung = 0x0002
	var result uintptr
	_, _, _ = procSendMessageTimeoutW.Call(h, msg, wparam, 0, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&result)))
}

// popupOrigin is where a window the browser opened by itself is placed on the
// desktop: a little inside the application window, in the density-independent
// units browsers measure the desktop in.
func (v *View) popupOrigin() (left, top int) {
	r, ok := windowRectOf(v.host.Handle)
	if !ok {
		return 120, 120
	}
	scale := float64(windowDPI(v.host.Handle)) / 96
	return int(float64(r.Left)/scale) + 80, int(float64(r.Top)/scale) + 80
}

// window is the browser window on display.
func (v *View) window() uintptr {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.cur == nil {
		return 0
	}
	return v.cur.hwnd
}

// Alive reports whether the view still has a browser behind it.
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
	// A browser with a window per page has nothing on display between two
	// pages; its view lives as long as the browser does.
	if multi {
		return true
	}
	return cur != nil && windowAlive(cur.hwnd)
}

// Ready reports whether the view can be shown: a browser window is in place
// and, for Chromium, the page area inside its frame has been measured.
// Showing it earlier would expose the browser's own title bar for a moment.
func (v *View) Ready() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return !v.released && v.cur != nil && v.cur.sized
}

// Visible reports whether the page is currently shown.
func (v *View) Visible() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.visible && v.cur != nil && v.cur.sized && !v.released
}

// SetBounds places the page at r, in pixels of the host window's client area.
// It is meant to be called on every frame: it also keeps the measurement of
// the browser frame up to date and puts the window back if the browser moved
// it.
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
		v.host.Run(func() {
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

// SetVisible shows or hides the page. A view that is not Ready stays hidden
// until it is.
//
// Hiding this way is for a moment: the page is only covered, and the browser
// goes on as if it were on screen, so it is back at once. A page that goes
// out of sight for longer is put to rest instead.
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

// Rest takes the page off the screen for as long as something else is shown
// in its place: another section of the application, the page of another
// profile. Unlike a page that is merely covered, the browser is told: its
// window is hidden as well. A browser left believing it is on screen while
// nothing it draws is displayed comes back with stale and torn content;
// one that knows draws the page afresh when it is shown again.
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
	// A window whose frame was not measured yet stays as it is: a browser
	// takes the page area away from a hidden window, and with it the only
	// thing the frame can be measured by. It is out of sight all the same,
	// inside the hidden container.
	var child uintptr
	if v.cur != nil && v.cur.sized {
		child = v.cur.hwnd
	}
	v.mu.Unlock()
	v.apply()
	if child != 0 {
		v.host.Run(func() {
			_, _, _ = procSetWindowPos.Call(child, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		})
	}
}

// frameInsets samples how far the page sits inside a Chromium frame.
func frameInsets(frame uintptr) (winRect, bool) {
	win, ok := windowRectOf(frame)
	if !ok {
		return winRect{}, false
	}
	var content winRect
	found := false
	for _, c := range childWindows(frame) {
		// The style bit is checked rather than IsWindowVisible: the frame is
		// measured while the whole view is still hidden.
		if windowClass(c) != chromiumContentClass || !styleVisible(c) {
			continue
		}
		r, ok := windowRectOf(c)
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
		return winRect{}, false
	}
	in := winRect{
		Left:   content.Left - win.Left,
		Top:    content.Top - win.Top,
		Right:  win.Right - content.Right,
		Bottom: win.Bottom - content.Bottom,
	}
	for _, d := range []int32{in.Left, in.Top, in.Right, in.Bottom} {
		if d < 0 || d > maxFrameInset {
			return winRect{}, false
		}
	}
	return in, true
}

// remeasureLocked samples how far the page sits inside the browser frame and
// reports whether the accepted insets changed. A sample is accepted once two
// consecutive samples agree, which filters the frames where the browser has
// not finished laying out after a resize.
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

// misplacedLocked reports whether the browser window is not where the view
// put it, and which of the windows waiting their turn showed themselves.
// Browsers restore their own saved position when they first show, and a page
// may move, resize or raise its window.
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
	win, ok := windowRectOf(v.cur.hwnd)
	box, ok2 := windowRectOf(v.container)
	if !ok || !ok2 {
		return false, strays
	}
	w, h := int32(max(v.rect.Dx(), 1)), int32(max(v.rect.Dy(), 1))
	in := v.cur.insets
	want := winRect{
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
	var in winRect
	sized := false
	if v.cur != nil {
		child, in, sized = v.cur.hwnd, v.cur.insets, v.cur.sized
	}
	container := v.container
	visible := v.visible && sized && child != 0
	wake := visible && v.wake
	if visible {
		v.wake = false
	}
	v.onScreen = visible
	v.mu.Unlock()
	w, h := r.Dx(), r.Dy()
	if w <= 0 || h <= 0 {
		visible = false
		w, h = 1, 1
	}
	const (
		rdwInvalidate  = 0x0001
		rdwErase       = 0x0004
		rdwAllChildren = 0x0080
		rdwFrame       = 0x0400
	)
	v.host.Run(func() {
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
		// The container first: a browser judges whether its window is on
		// display at the moment the window is shown, and is not told when
		// something around it appears later. A window that was shown while
		// the container was hidden, or was put to rest, is therefore taken
		// through hiding and showing once more now that it can be seen;
		// without that its page stays frozen as a hidden one.
		box(swpShowWindow)
		if wake && child != 0 {
			_, _, _ = procSetWindowPos.Call(child, 0, 0, 0, 0, 0,
				swpHideWindow|swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate)
		}
		place(swpShowWindow)
		if wake && child != 0 {
			_, _, _ = procRedrawWindow.Call(child, 0, 0, rdwInvalidate|rdwErase|rdwAllChildren|rdwFrame)
			// A child window is never activated by Windows; without this
			// a browser that was hidden draws itself as inactive.
			_, _, _ = procPostMessageW.Call(child, wmActivate, waActive, 0)
		}
	})
}

var (
	backdropMu    sync.Mutex
	backdropColor = color.NRGBA{A: 255}
	backdropBrush uintptr
)

// SetBackground sets the colour of the area behind the page: what shows
// through for an instant while the browser catches up with a resize. It is
// meant to follow the application theme, so that a light theme never gets a
// dark flash there, nor a dark theme a light one.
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
	v.host.Run(func() { applyBackdrop(container, c) })
}

func applyBackdrop(container uintptr, c color.NRGBA) {
	backdropMu.Lock()
	defer backdropMu.Unlock()
	brush, _, _ := procCreateSolidBrush.Call(uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16)
	if brush == 0 {
		return
	}
	// The brush belongs to the window class, so every view follows.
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

// Focus gives the keyboard to the page.
func (v *View) Focus() {
	if v == nil {
		return
	}
	child := v.window()
	if !windowAlive(child) {
		return
	}
	v.host.Run(func() { _, _, _ = procSetFocus.Call(child) })
}

func (v *View) keepActive() {
	if v == nil || v.chromium {
		return
	}
	child := v.window()
	if !windowAlive(child) {
		return
	}
	v.host.Run(func() {
		sendTimeout(child, wmActivate, waActive)
		sendTimeout(child, wmSetFocus, 0)
	})
}

// Snapshot captures the page as it is currently rendered, or nil when the
// browser does not deliver a frame.
//
// The capture runs on the thread that owns the app window. While the browser
// renders into our bitmap it sends messages to its parent, and only a thread
// waiting inside a window call can answer them: from any other thread the two
// processes would wait on each other forever.
func (v *View) Snapshot() *image.RGBA {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	var in winRect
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
	v.host.Run(func() { img = capture(child, size, in) })
	return img
}

func capture(child uintptr, size image.Point, in winRect) *image.RGBA {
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

// Release removes the view from the app window. The browser windows in it
// are destroyed with it.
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
	v.host.Run(func() {
		for _, c := range []uintptr{container, lot} {
			if c != 0 {
				_, _, _ = procDestroyWindow.Call(c)
			}
		}
	})
}

// killJob ties the lifetime of browser processes to this process: the job is
// closed, and everything in it killed, when the app exits for any reason.
type killJob struct{ handle windows.Handle }

func newKillJob() *killJob {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(h)
		return nil
	}
	return &killJob{handle: h}
}

// active is the number of processes running in the job.
func (j *killJob) active() int {
	if j == nil || j.handle == 0 {
		return 0
	}
	// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION
	var info struct {
		TotalUserTime, TotalKernelTime           int64
		ThisPeriodUserTime, ThisPeriodKernelTime int64
		TotalPageFaultCount                      uint32
		TotalProcesses                           uint32
		ActiveProcesses                          uint32
		TotalTerminatedProcesses                 uint32
	}
	const jobObjectBasicAccountingInformation = 1
	if err := windows.QueryInformationJobObject(j.handle, jobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return 0
	}
	return int(info.ActiveProcesses)
}

func (j *killJob) close() {
	if j == nil || j.handle == 0 {
		return
	}
	_ = windows.CloseHandle(j.handle)
	j.handle = 0
}

func killProcessTree(pid int) {
	if pid <= 0 {
		return
	}
	for p := range processTree(uint32(pid)) {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, p)
		if err != nil {
			continue
		}
		_ = windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
	}
}
