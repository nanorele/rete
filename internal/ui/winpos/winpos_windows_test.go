//go:build windows

package winpos

import "testing"

func TestMinimizedIsFalseWithoutAWindow(t *testing.T) {
	if Minimized(0) {
		t.Error("no window handle must not count as a minimized window")
	}
	if Minimized(^uintptr(0) - 7) {
		t.Error("a handle that names no window must not count as a minimized window")
	}
}
