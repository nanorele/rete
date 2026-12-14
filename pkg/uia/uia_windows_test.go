//go:build windows && (amd64 || arm64)

package uia

import (
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func newAutomation(t *testing.T) *Automation {
	t.Helper()
	a, err := New(PropName, PropClassName)
	if err != nil {
		t.Skip("ui automation is unavailable:", err)
	}
	t.Cleanup(a.Release)
	return a
}

func TestReleaseIsSafeOnNilAndTwice(t *testing.T) {
	var e *Element
	e.Release()
	var none *Automation
	none.Release()
	a, err := New()
	if err != nil {
		t.Skip("ui automation is unavailable:", err)
	}
	a.Release()
	a.Release()
}

func TestDesktopElementHasAClassAndABox(t *testing.T) {
	a := newAutomation(t)
	root := a.FromHandle(uintptr(windows.GetDesktopWindow()))
	if root == nil {
		t.Fatal("no element for the desktop window")
	}
	defer root.Release()
	if root.ClassName() == "" {
		t.Fatal("the desktop element has no class name")
	}
	r, ok := root.BoundingRect()
	if !ok || r.Right <= r.Left || r.Bottom <= r.Top {
		t.Fatalf("desktop bounds = %+v, %v", r, ok)
	}
}

func TestDesktopChildrenCanBeWalked(t *testing.T) {
	a := newAutomation(t)
	root := a.FromHandle(uintptr(windows.GetDesktopWindow()))
	if root == nil {
		t.Fatal("no element for the desktop window")
	}
	defer root.Release()
	child := a.FirstChild(root)
	if child == nil {
		t.Skip("the desktop has no windows in this session")
	}
	defer child.Release()
	parent := a.Parent(child)
	if parent == nil {
		t.Fatal("a top-level window has no parent")
	}
	defer parent.Release()
	if parent.ClassName() != root.ClassName() {
		t.Fatalf("parent class %q, want the desktop's %q", parent.ClassName(), root.ClassName())
	}
}

type fakePatternHost struct {
	element   *Element
	untyped   *Element
	typed     *Element
	supported map[uintptr]windows.GUID
	asked     []windows.GUID
	calls     []string
}

func newFakePatternHost(supported map[uintptr]windows.GUID) *fakePatternHost {
	f := &fakePatternHost{supported: supported}
	release := syscall.NewCallback(func(this *Element) uintptr { return 0 })
	method := func(name string) uintptr {
		return syscall.NewCallback(func(this *Element) uintptr {
			f.calls = append(f.calls, name)
			return 0
		})
	}
	f.untyped = &Element{vtbl: &[64]uintptr{comRelease: release, 3: method("unknown.3"), 4: method("unknown.4")}}
	f.typed = &Element{vtbl: &[64]uintptr{comRelease: release, 3: method("typed.3"), 4: method("typed.4")}}
	f.element = &Element{vtbl: &[64]uintptr{
		comRelease: release,
		14: syscall.NewCallback(func(this *Element, id uintptr, iid *windows.GUID, out **Element) uintptr {
			f.asked = append(f.asked, *iid)
			if want, ok := f.supported[id]; ok && want == *iid {
				*out = f.typed
			}
			return 0
		}),
		16: syscall.NewCallback(func(this *Element, id uintptr, out **Element) uintptr {
			if _, ok := f.supported[id]; ok {
				*out = f.untyped
			}
			return 0
		}),
	}}
	return f
}

func deepen(n int) byte {
	var pad [1024]byte
	pad[n%len(pad)] = byte(n)
	if n > 0 {
		return deepen(n-1) + pad[n%len(pad)]
	}
	return pad[0]
}

func onGrownStack(fn func()) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	deepen(512)
	fn()
}

var (
	testIIDInvoke        = windows.GUID{Data1: 0xfb377fbe, Data2: 0x8ea6, Data3: 0x46d5, Data4: [8]byte{0x9c, 0x73, 0x64, 0x99, 0x64, 0x2d, 0x30, 0x59}}
	testIIDSelectionItem = windows.GUID{Data1: 0xa8efa66a, Data2: 0x0fda, Data3: 0x421a, Data4: [8]byte{0x91, 0x94, 0x38, 0x02, 0x1f, 0x35, 0x78, 0xea}}
	testIIDLegacy        = windows.GUID{Data1: 0x828055ad, Data2: 0x355b, Data3: 0x4435, Data4: [8]byte{0x86, 0xd5, 0x3b, 0x51, 0xc1, 0x4a, 0x9b, 0x1b}}
)

func TestPatternUsesTypedInterface(t *testing.T) {
	f := newFakePatternHost(map[uintptr]windows.GUID{
		patternSelectionItem: testIIDSelectionItem,
		patternInvoke:        testIIDInvoke,
		patternLegacy:        testIIDLegacy,
	})
	var selected, pressed error
	onGrownStack(func() {
		selected = f.element.Select()
		pressed = f.element.Press()
	})
	if selected != nil || pressed != nil {
		t.Fatalf("select = %v, press = %v", selected, pressed)
	}
	if len(f.calls) != 2 || f.calls[0] != "typed.3" || f.calls[1] != "typed.3" {
		t.Fatalf("pattern methods were called as %v, want them on the interface asked for by its id", f.calls)
	}
	if len(f.asked) != 2 || f.asked[0] != testIIDSelectionItem || f.asked[1] != testIIDInvoke {
		t.Fatalf("interfaces asked for = %v", f.asked)
	}
}

func TestPressFallsBackToTheLegacyInterface(t *testing.T) {
	f := newFakePatternHost(map[uintptr]windows.GUID{patternLegacy: testIIDLegacy})
	var selected, pressed error
	onGrownStack(func() {
		pressed = f.element.Press()
		selected = f.element.Select()
	})
	if pressed != nil {
		t.Fatalf("press = %v", pressed)
	}
	if len(f.calls) != 1 || f.calls[0] != "typed.4" {
		t.Fatalf("the default action was called as %v", f.calls)
	}
	if selected != ErrPattern {
		t.Fatalf("select on an element without the pattern = %v", selected)
	}
}

type testControls struct {
	button, radio, check uintptr
}

var (
	testHostClass  sync.Once
	testHostClicks atomic.Int32
)

var (
	testUser32           = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW = testUser32.NewProc("RegisterClassExW")
	procCreateWindowExW  = testUser32.NewProc("CreateWindowExW")
	procDefWindowProcW   = testUser32.NewProc("DefWindowProcW")
	procDestroyWindow    = testUser32.NewProc("DestroyWindow")
	procGetMessageW      = testUser32.NewProc("GetMessageW")
	procDispatchMessageW = testUser32.NewProc("DispatchMessageW")
	procPostMessageW     = testUser32.NewProc("PostMessageW")
	procPostQuitMessage  = testUser32.NewProc("PostQuitMessage")
	procSendMessageW     = testUser32.NewProc("SendMessageW")
)

func newTestControls(t *testing.T) *testControls {
	t.Helper()
	const (
		wmDestroy       = 0x0002
		wmClose         = 0x0010
		wmCommand       = 0x0111
		wsPopup         = 0x80000000
		wsVisible       = 0x10000000
		wsChild         = 0x40000000
		wsExToolWindow  = 0x00000080
		wsExNoActivate  = 0x08000000
		bsAutoCheckBox  = 0x3
		bsAutoRadio     = 0x9
		buttonCommandID = 100
	)
	type wndClassEx struct {
		size       uint32
		style      uint32
		wndProc    uintptr
		clsExtra   int32
		wndExtra   int32
		instance   windows.Handle
		icon       windows.Handle
		cursor     windows.Handle
		background windows.Handle
		menuName   *uint16
		className  *uint16
		iconSm     windows.Handle
	}
	type msg struct {
		hwnd    uintptr
		message uint32
		wParam  uintptr
		lParam  uintptr
		time    uint32
		x, y    int32
		private uint32
	}
	c := &testControls{}
	ready := make(chan uintptr, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		name, _ := windows.UTF16PtrFromString("ReteUIATestHost")
		button, _ := windows.UTF16PtrFromString("BUTTON")
		testHostClass.Do(func() {
			cls := wndClassEx{className: name}
			cls.size = uint32(unsafe.Sizeof(cls))
			cls.wndProc = syscall.NewCallback(func(hwnd uintptr, m uint32, wp, lp uintptr) uintptr {
				switch m {
				case wmCommand:
					if wp&0xffff == buttonCommandID {
						testHostClicks.Add(1)
					}
				case wmDestroy:
					_, _, _ = procPostQuitMessage.Call(0)
				}
				r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(m), wp, lp)
				return r
			})
			_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls)))
		})
		host, _, _ := procCreateWindowExW.Call(wsExToolWindow|wsExNoActivate, uintptr(unsafe.Pointer(name)), 0,
			wsPopup|wsVisible, ^uintptr(31999), ^uintptr(31999), 300, 120, 0, 0, 0, 0)
		if host == 0 {
			ready <- 0
			return
		}
		child := func(style, id, x uintptr) uintptr {
			h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(button)), uintptr(unsafe.Pointer(button)),
				wsChild|wsVisible|style, x, 10, 90, 30, host, id, 0, 0)
			return h
		}
		c.button = child(0, buttonCommandID, 10)
		c.radio = child(bsAutoRadio, 101, 100)
		c.check = child(bsAutoCheckBox, 102, 190)
		ready <- host
		var m msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	host := <-ready
	if host == 0 || c.button == 0 || c.radio == 0 || c.check == 0 {
		t.Skip("could not create native test controls")
	}
	t.Cleanup(func() {
		_, _, _ = procPostMessageW.Call(host, wmClose, 0, 0)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
	return c
}

func checked(hwnd uintptr) bool {
	const bmGetCheck = 0x00f0
	r, _, _ := procSendMessageW.Call(hwnd, bmGetCheck, 0, 0)
	return r == 1
}

func TestPressAndSelectDriveRealControls(t *testing.T) {
	a := newAutomation(t)
	c := newTestControls(t)
	element := func(hwnd uintptr) *Element {
		e := a.FromHandle(hwnd)
		if e == nil {
			t.Fatal("no element for a native control")
		}
		t.Cleanup(e.Release)
		return e
	}
	clicks := testHostClicks.Load()
	if err := element(c.button).Press(); err != nil {
		t.Fatalf("pressing a push button = %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for testHostClicks.Load() == clicks && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if testHostClicks.Load() == clicks {
		t.Error("the push button was not clicked")
	}
	if err := element(c.radio).Select(); err != nil {
		t.Fatalf("selecting a radio button = %v", err)
	}
	if !checked(c.radio) {
		t.Error("the radio button was not selected")
	}
	if err := element(c.check).Press(); err != nil {
		t.Fatalf("pressing a check box = %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for !checked(c.check) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !checked(c.check) {
		t.Error("the check box was not checked by its default action")
	}
}
