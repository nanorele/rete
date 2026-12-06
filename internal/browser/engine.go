// Package browser drives the web browsers installed on the machine as the
// rendering engines of the Explorer section. Each session profile owns one
// browser process with its own data directory and its own proxy, and every
// request the browser makes is recorded into the profile's request journal.
package browser

import (
	"sync"
)

type EngineKind string

const (
	EngineChrome  EngineKind = "chrome"
	EngineEdge    EngineKind = "edge"
	EngineFirefox EngineKind = "firefox"
)

// Chromium reports whether the engine speaks the Chrome DevTools Protocol.
func (k EngineKind) Chromium() bool { return k == EngineChrome || k == EngineEdge }

func (k EngineKind) Label() string {
	switch k {
	case EngineChrome:
		return "Chrome"
	case EngineEdge:
		return "Edge"
	case EngineFirefox:
		return "Firefox"
	}
	return string(k)
}

// AllEngines lists the supported engines in display order.
var AllEngines = []EngineKind{EngineChrome, EngineEdge, EngineFirefox}

type Engine struct {
	Kind EngineKind
	Path string
}

var (
	detectOnce sync.Once
	detected   []Engine
	detectHook func() []Engine
)

// Detect returns the supported browsers found on this machine.
func Detect() []Engine {
	if detectHook != nil {
		return detectHook()
	}
	detectOnce.Do(func() { detected = detectEngines() })
	return detected
}

// Find returns the installed engine of the given kind.
func Find(kind EngineKind) (Engine, bool) {
	for _, e := range Detect() {
		if e.Kind == kind {
			return e, true
		}
	}
	return Engine{}, false
}

// DefaultEngine picks the engine a new profile starts with: the first
// installed one, or Chrome when none is installed.
func DefaultEngine() EngineKind {
	if list := Detect(); len(list) > 0 {
		return list[0].Kind
	}
	return EngineChrome
}

// ExtensionsURL is the address of the page where the browser's extensions are
// listed, switched on and off, configured and removed.
func (k EngineKind) ExtensionsURL() string {
	switch k {
	case EngineFirefox:
		return "about:addons"
	case EngineEdge:
		return "edge://extensions/"
	}
	return "chrome://extensions/"
}

// StoreURL is where extensions for the browser are found and installed from.
func (k EngineKind) StoreURL() string {
	switch k {
	case EngineFirefox:
		return "https://addons.mozilla.org/firefox/extensions/"
	case EngineEdge:
		return "https://microsoftedge.microsoft.com/addons/"
	}
	return "https://chromewebstore.google.com/"
}
