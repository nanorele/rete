//go:build !windows

package browser

import (
	"errors"
	"image"
	"image/color"
	"os"
)

// EmbedSupported reports whether browser windows can be hosted inside the app
// window on this platform.
const EmbedSupported = false

var errEmbedUnsupported = errors.New("embedding browser windows is not supported on this platform")

func browserFrames(int, uintptr) []uintptr { return nil }

func claimFrame(uintptr, uintptr) {}

func frameShown(uintptr) bool { return false }
func frameSized(uintptr) bool { return false }

type frameScan struct {
	pid  int
	host uintptr
}

func (s *frameScan) frames() []uintptr { return nil }

func frameWidth(uintptr) int            { return 0 }
func frameTopInset(uintptr) (int, bool) { return 0, false }

// NativeHost is the app window browser views are hosted in.
type NativeHost struct {
	Handle uintptr
	Run    func(func())
}

// View is a browser window hosted in the app window.
type View struct{ host NativeHost }

func (h NativeHost) valid() bool { return false }

// newView is unavailable here: browser windows stay separate top-level windows.
func newView(NativeHost, bool) (*View, error) { return nil, errEmbedUnsupported }

func (v *View) attach(uintptr) bool     { return false }
func (v *View) add(uintptr) bool        { return false }
func (v *View) park(uintptr) bool       { return false }
func (v *View) show(uintptr) bool       { return false }
func (v *View) drop(uintptr)            {}
func (v *View) window() uintptr         { return 0 }
func (v *View) popupOrigin() (int, int) { return 120, 120 }
func (v *View) caughtUnseen() bool      { return false }

func (v *View) Alive() bool               { return false }
func (v *View) Visible() bool             { return false }
func (v *View) Ready() bool               { return false }
func (v *View) SetBounds(image.Rectangle) {}
func (v *View) SetVisible(bool)           {}
func (v *View) Rest()                     {}
func (v *View) SetBackground(color.NRGBA) {}
func (v *View) Focus()                    {}
func (v *View) Snapshot() *image.RGBA     { return nil }
func (v *View) Release()                  {}

type killJob struct{}

func newKillJob() *killJob { return nil }
func (j *killJob) close()  {}

func killProcessTree(pid int) {
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
