//go:build windows

package embed

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"rete/internal/persist"
	"rete/pkg/debuglog"

	"golang.org/x/sys/windows"
)

var procGetObjectType = gdi32.NewProc("GetObjectType")

func TestWindowDPIWithoutGetDpiForWindow(t *testing.T) {
	old := dpiProc
	dpiProc = user32.NewProc("ReteNoSuchProcedure")
	t.Cleanup(func() { dpiProc = old })
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("on a Windows without GetDpiForWindow the application panics: %v", r)
		}
	}()
	if dpi := windowDPI(0); dpi < 96 || dpi > 960 {
		t.Fatalf("windowDPI = %d", dpi)
	}
	if w := FrameWidth(0); w != 0 {
		t.Fatalf("frameWidth of no window = %d", w)
	}
	dpiProc = old
	if dpi := windowDPI(0); dpi < 96 || dpi > 960 {
		t.Fatalf("windowDPI of no window = %d, want the screen's", dpi)
	}
}

func TestBackdropBrushIsKeptWhenTheViewIsGone(t *testing.T) {
	was := color.NRGBA{R: 0x33, G: 0x22, B: 0x11, A: 255}
	brush, _, _ := procCreateSolidBrush.Call(0x00112233)
	if brush == 0 {
		t.Fatal("no brush")
	}
	backdropMu.Lock()
	oldBrush, oldColor := backdropBrush, backdropColor
	backdropBrush, backdropColor = brush, was
	backdropMu.Unlock()
	t.Cleanup(func() {
		backdropMu.Lock()
		backdropBrush, backdropColor = oldBrush, oldColor
		backdropMu.Unlock()
		_, _, _ = procDeleteObject.Call(brush)
	})

	applyBackdrop(0, color.NRGBA{R: 200, A: 255})

	backdropMu.Lock()
	gotBrush, gotColor := backdropBrush, backdropColor
	backdropMu.Unlock()
	if kind, _, _ := procGetObjectType.Call(brush); kind == 0 {
		t.Errorf("the brush the window class still paints with was deleted although the new one could not be set")
	}
	if gotBrush != brush || gotColor != was {
		t.Errorf("a colour that was not applied is remembered as the current one (%v): setting it again would be skipped", gotColor)
	}
}

func TestWindowThatCouldNotBeMovedIsLogged(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })
	logPath := filepath.Join(t.TempDir(), debuglog.FileName)
	debuglog.Enable(logPath)
	t.Cleanup(debuglog.Disable)
	v := &View{Host: Host{Handle: 1, Run: func(f func()) { f() }}, chromium: true, frames: make(map[uintptr]*viewFrame)}
	v.adopt(0, 1, true)
	log, _ := os.ReadFile(logPath)
	if !strings.Contains(string(log), "could not be moved into the application window") {
		t.Fatalf("a browser window that stayed outside the application window left no trace in the diagnostic log: %q", log)
	}
}

func newMessageWindow(t *testing.T) uintptr {
	t.Helper()
	class, _ := windows.UTF16PtrFromString("STATIC")
	const hwndMessage = ^uintptr(2)
	h, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 10, 10, hwndMessage, 0, 0, 0)
	if h == 0 {
		t.Skip("no message window:", err)
	}
	t.Cleanup(func() { _, _, _ = procDestroyWindow.Call(h) })
	return h
}

func TestViewApplyEmptyRectKeepsWake(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	frame := &viewFrame{hwnd: newMessageWindow(t), sized: true}
	v := &View{
		Host:      Host{Handle: 1, Run: func(f func()) { f() }},
		container: newMessageWindow(t),
		frames:    map[uintptr]*viewFrame{},
		cur:       frame,
		rect:      image.Rectangle{Max: initialViewSize},
		wake:      true,
	}
	v.frames[frame.hwnd] = frame
	v.SetBounds(image.Rectangle{})
	v.SetVisible(true)
	v.mu.Lock()
	wake, onScreen := v.wake, v.onScreen
	v.mu.Unlock()
	if onScreen {
		t.Error("a view with an empty rectangle is hidden but counts as shown")
	}
	if !wake {
		t.Error("the wake-up of a view was spent while it stayed hidden behind an empty rectangle")
	}
	v.SetBounds(image.Rect(0, 0, 200, 100))
	v.mu.Lock()
	wake, onScreen = v.wake, v.onScreen
	v.mu.Unlock()
	if !onScreen || wake {
		t.Errorf("after a real size the view is shown=%v with a pending wake-up=%v, want it shown and woken", onScreen, wake)
	}
	v.SetBounds(image.Rect(0, 0, 220, 100))
	v.mu.Lock()
	wake = v.wake
	v.mu.Unlock()
	if wake {
		t.Error("a resize of a shown view asked for another wake-up")
	}
}
