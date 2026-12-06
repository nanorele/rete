//go:build !windows

package browser

import "testing"

func newTestHost(*testing.T) NativeHost { return NativeHost{} }

type frameWatch struct{ notes []string }

func watchFrames(func() int, uintptr) *frameWatch { return &frameWatch{} }

func (w *frameWatch) finish() (samples, onScreen, taskbar int64) { return 0, 0, 0 }
