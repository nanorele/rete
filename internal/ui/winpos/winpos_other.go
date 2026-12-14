//go:build !windows && !(linux && !nox11)

package winpos

import "github.com/nanorele/gio/io/event"

func HandleFromEvent(event.Event) (uintptr, bool) { return 0, false }

func Visible(uintptr) bool { return true }

func Minimized(uintptr) bool { return false }

func Position(uintptr) (int, int, bool) { return 0, 0, false }

func MoveTo(uintptr, int, int) bool { return false }

func Wayland() bool { return false }

func Parent() func() (string, func()) { return nil }
