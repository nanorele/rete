//go:build linux

package wlnest

import "time"

const (
	maxPoolBytes    = 1 << 30
	maxBufferSide   = 16384
	maxBufferPixels = 64 << 20
	maxPendingFDs   = 32

	maxClipboardBytes = 8 << 20
	maxPendingPastes  = 16
)

const (
	transferTimeout = 2 * time.Second
	freshCopy       = time.Second
	scrollRest      = 120 * time.Millisecond
)
