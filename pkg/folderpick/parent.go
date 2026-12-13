package folderpick

import "sync"

var (
	parentMu sync.Mutex
	parentFn func() (string, func())
)

func SetParentWindow(fn func() (string, func())) {
	parentMu.Lock()
	parentFn = fn
	parentMu.Unlock()
}

func parentWindow() (string, func()) {
	parentMu.Lock()
	fn := parentFn
	parentMu.Unlock()
	if fn == nil {
		return "", func() {}
	}
	handle, release := fn()
	if release == nil {
		release = func() {}
	}
	return handle, release
}
