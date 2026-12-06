//go:build windows

package browser

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetMessageW       = user32.NewProc("GetMessageW")
	procDispatchMessageW  = user32.NewProc("DispatchMessageW")
	procPostThreadMessage = user32.NewProc("PostThreadMessageW")
)

// newTestHost creates a top-level window that is never shown and runs its
// message loop on a thread of its own. Browser windows moved into it stay
// invisible, so live tests do not put anything on the desktop.
func newTestHost(t *testing.T) NativeHost {
	t.Helper()
	if err := registerHostClass(); err != nil {
		t.Fatal(err)
	}
	const wmApp = 0x8000
	type msg struct {
		Hwnd    uintptr
		Message uint32
		WParam  uintptr
		LParam  uintptr
		Time    uint32
		Pt      struct{ X, Y int32 }
	}
	funcs := make(chan func(), 64)
	ready := make(chan uintptr, 1)
	var thread atomic.Uint32
	go func() {
		runtime.LockOSThread()
		thread.Store(windows.GetCurrentThreadId())
		inst, _, _ := procGetModuleHandleW.Call(0)
		h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(hostClassName)), 0,
			wsClipChildren, 0, 0, 1400, 900, 0, 0, inst, 0)
		ready <- h
		var m msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			if m.Hwnd == 0 && m.Message == wmApp {
			drain:
				for {
					select {
					case f := <-funcs:
						f()
					default:
						break drain
					}
				}
				continue
			}
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	hwnd := <-ready
	if hwnd == 0 {
		t.Fatal("could not create the host window")
	}
	run := func(f func()) {
		done := make(chan struct{})
		funcs <- func() { defer close(done); f() }
		_, _, _ = procPostThreadMessage.Call(uintptr(thread.Load()), wmApp, 0, 0)
		select {
		case <-done:
		case <-time.After(20 * time.Second):
		}
	}
	t.Cleanup(func() {
		run(func() { _, _, _ = procDestroyWindow.Call(hwnd) })
		_, _, _ = procPostThreadMessage.Call(uintptr(thread.Load()), 0x0012, 0, 0)
	})
	return NativeHost{Handle: hwnd, Run: run}
}

// frameWatch samples the top-level browser frames of a process tree and
// counts the samples in which one of them was exposed: displayed on the
// desktop, or eligible for a taskbar button.
type frameWatch struct {
	stop     chan struct{}
	done     chan struct{}
	samples  atomic.Int64
	onScreen atomic.Int64
	taskbar  atomic.Int64
	mu       sync.Mutex
	notes    []string
}

func watchFrames(pid func() int, host uintptr) *frameWatch {
	w := &frameWatch{stop: make(chan struct{}), done: make(chan struct{})}
	start := time.Now()
	go func() {
		defer close(w.done)
		for {
			select {
			case <-w.stop:
				return
			default:
			}
			for _, h := range browserFrames(pid(), host) {
				style, _, _ := procGetWindowLongPtrW.Call(h, gwlStyle)
				if style&wsVisible == 0 {
					continue
				}
				r, _ := windowRectOf(h)
				// A minimized window counts too: one without a taskbar
				// button is drawn as a caption stub on the desktop.
				shown := onDesktop(h)
				button := frameOwner(h) == 0
				if shown {
					w.onScreen.Add(1)
				}
				if button {
					w.taskbar.Add(1)
				}
				if shown || button {
					w.mu.Lock()
					if len(w.notes) < 12 {
						w.notes = append(w.notes, fmt.Sprintf("+%dms %#x %q %v onScreen=%v taskbar=%v", time.Since(start).Milliseconds(), h, windowTitle(h), r, shown, button))
					}
					w.mu.Unlock()
				}
			}
			w.samples.Add(1)
			time.Sleep(time.Millisecond)
		}
	}()
	return w
}

func (w *frameWatch) finish() (samples, onScreen, taskbar int64) {
	close(w.stop)
	<-w.done
	return w.samples.Load(), w.onScreen.Load(), w.taskbar.Load()
}
