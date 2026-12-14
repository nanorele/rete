//go:build !windows && (!linux || nox11)

package embed

import (
	"context"
	"errors"
	"image"
	"image/color"
	"time"

	"rete/internal/browser/engine"
)

const Supported = false

const RevealAfterFrame = false

var errEmbedUnsupported = errors.New("embedding browser windows is not supported on this platform")

func (v *View) Env() []string { return nil }

func (v *View) Drawn() bool { return false }

func (v *View) AwaitWindow(context.Context, <-chan struct{}, time.Duration) error { return nil }

func HostPending(Host) bool { return false }

func CanHost(engine.Kind, Host) bool { return false }

func BrowserFrames(int, uintptr) []uintptr { return nil }

func ClaimFrame(uintptr, uintptr) {}

func FrameShown(uintptr) bool  { return false }
func FrameSized(uintptr) bool  { return false }
func FrameTitled(uintptr) bool { return true }

type FrameScan struct {
	Pid  int
	Host uintptr
}

func (s *FrameScan) Frames() []uintptr { return nil }

func FrameWidth(uintptr) int            { return 0 }
func FrameTopInset(uintptr) (int, bool) { return 0, false }

type Host struct {
	Handle     uintptr
	Run        func(func())
	Wayland    bool
	Invalidate func()
	Parent     func() (string, func())
}

type View struct{ Host Host }

func (h Host) valid() bool { return false }

func New(Host, bool) (*View, error) { return nil, errEmbedUnsupported }

func (v *View) Attach(uintptr) bool     { return false }
func (v *View) Add(uintptr) bool        { return false }
func (v *View) Park(uintptr) bool       { return false }
func (v *View) Show(uintptr) bool       { return false }
func (v *View) Drop(uintptr)            {}
func (v *View) window() uintptr         { return 0 }
func (v *View) PopupOrigin() (int, int) { return 120, 120 }
func (v *View) CaughtUnseen() bool      { return false }

func (v *View) Alive() bool               { return false }
func (v *View) Visible() bool             { return false }
func (v *View) Ready() bool               { return false }
func (v *View) SetBounds(image.Rectangle) {}
func (v *View) SetVisible(bool)           {}
func (v *View) Rest()                     {}
func (v *View) SetBackground(color.NRGBA) {}
func (v *View) Focus()                    {}
func (v *View) KeepActive()               {}
func (v *View) Recheck()                  {}
func (v *View) BrowserTitle(int) string   { return "" }
func (v *View) CloseBrowser(int)          {}
func (v *View) Snapshot() *image.RGBA     { return nil }
func (v *View) Release()                  {}

func RemoteReady(bool, string, *View) (ready, known bool) { return false, false }
