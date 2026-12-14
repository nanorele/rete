//go:build windows

package browser

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/profile"
	"rete/internal/persist"
	"rete/pkg/proc"

	"golang.org/x/sys/windows"
)

var (
	testUser32            = windows.NewLazySystemDLL("user32.dll")
	procGetMessageW       = testUser32.NewProc("GetMessageW")
	procDispatchMessageW  = testUser32.NewProc("DispatchMessageW")
	procPostThreadMessage = testUser32.NewProc("PostThreadMessageW")
	procCreateWindowExW   = testUser32.NewProc("CreateWindowExW")
	procDestroyWindow     = testUser32.NewProc("DestroyWindow")
	procGetWindowLongPtrW = testUser32.NewProc("GetWindowLongPtrW")
	procGetModuleHandleW  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

const (
	gwlStyle       = ^uintptr(15)
	wsVisible      = 0x10000000
	wsClipChildren = 0x02000000
)

func TestBrowserThatCouldNotBePutInTheJobIsStillStoppedWithItsSession(t *testing.T) {
	persist.SetConfigOverride(t.TempDir())
	t.Cleanup(func() { persist.SetConfigOverride("") })

	logPath := enableTestLog(t, t.TempDir())
	s := newTestSession(t, nil)
	s.Profile = profile.Profile{ID: "abcdef123", Engine: engine.Chrome}
	s.job = proc.NewJob()
	s.keepJob(false, errors.New("access denied"))
	if s.job != nil {
		t.Fatalf("the session keeps a job its browser is not in: stopping would close the job and leave the browser running")
	}
	log, _ := os.ReadFile(logPath)
	if !strings.Contains(string(log), "chrome/abcdef") || !strings.Contains(string(log), "job") {
		t.Fatalf("the diagnostic log does not mention it: %q", log)
	}

	inJob := newTestSession(t, nil)
	inJob.job = proc.NewJob()
	t.Cleanup(func() { inJob.job.Close() })
	inJob.keepJob(true, nil)
	if inJob.job == nil {
		t.Fatalf("a browser that is in its job lost it")
	}
}

func newTestHost(t *testing.T) embed.Host {
	t.Helper()
	if err := embed.RegisterHostClass(); err != nil {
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
		hostClass, _ := windows.UTF16PtrFromString(embed.HostClass)
		inst, _, _ := procGetModuleHandleW.Call(0)
		h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(hostClass)), 0,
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
	return embed.Host{Handle: hwnd, Run: run}
}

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
			for _, h := range embed.BrowserFrames(pid(), host) {
				style, _, _ := procGetWindowLongPtrW.Call(h, gwlStyle)
				if style&wsVisible == 0 {
					continue
				}
				r, _ := embed.WindowRectOf(h)
				shown := embed.OnDesktop(h)
				button := embed.FrameOwner(h) == 0
				if shown {
					w.onScreen.Add(1)
				}
				if button {
					w.taskbar.Add(1)
				}
				if shown || button {
					w.mu.Lock()
					if len(w.notes) < 12 {
						w.notes = append(w.notes, "+"+strconv.FormatInt(time.Since(start).Milliseconds(), 10)+"ms 0x"+strconv.FormatUint(uint64(h), 16)+" "+strconv.Quote(embed.WindowTitle(h))+" {"+strconv.Itoa(int(r.Left))+" "+strconv.Itoa(int(r.Top))+" "+strconv.Itoa(int(r.Right))+" "+strconv.Itoa(int(r.Bottom))+"} onScreen="+strconv.FormatBool(shown)+" taskbar="+strconv.FormatBool(button))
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
