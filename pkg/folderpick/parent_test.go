package folderpick

import "testing"

func TestParentWindow(t *testing.T) {
	defer SetParentWindow(nil)

	SetParentWindow(nil)
	h, release := parentWindow()
	release()
	if h != "" {
		t.Fatalf("no provider must give an empty handle, got %q", h)
	}

	released := 0
	SetParentWindow(func() (string, func()) {
		return "wayland:abc", func() { released++ }
	})
	h, release = parentWindow()
	if h != "wayland:abc" {
		t.Fatalf("handle = %q, want wayland:abc", h)
	}
	release()
	if released != 1 {
		t.Fatalf("release ran %d times, want 1", released)
	}

	SetParentWindow(func() (string, func()) { return "x11:1f", nil })
	h, release = parentWindow()
	release()
	if h != "x11:1f" {
		t.Fatalf("handle = %q, want x11:1f", h)
	}
}
