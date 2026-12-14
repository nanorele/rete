package engine

import (
	"sync"
)

type Kind string

const (
	Chrome  Kind = "chrome"
	Edge    Kind = "edge"
	Firefox Kind = "firefox"
)

func (k Kind) Chromium() bool { return k == Chrome || k == Edge }

func (k Kind) Label() string {
	switch k {
	case Chrome:
		return "Chrome"
	case Edge:
		return "Edge"
	case Firefox:
		return "Firefox"
	}
	return string(k)
}

var All = []Kind{Chrome, Edge, Firefox}

type Installed struct {
	Kind Kind
	Path string
}

var (
	detectOnce sync.Once
	detected   []Installed
	detectHook func() []Installed
)

func Detect() []Installed {
	if detectHook != nil {
		return detectHook()
	}
	detectOnce.Do(func() { detected = detectEngines() })
	return detected
}

func Find(kind Kind) (Installed, bool) {
	for _, e := range Detect() {
		if e.Kind == kind {
			return e, true
		}
	}
	return Installed{}, false
}

func Default() Kind {
	if list := Detect(); len(list) > 0 {
		return list[0].Kind
	}
	return Chrome
}

func (k Kind) ExtensionsURL() string {
	switch k {
	case Firefox:
		return "about:addons"
	case Edge:
		return "edge://extensions/"
	}
	return "chrome://extensions/"
}

func (k Kind) StoreURL() string {
	switch k {
	case Firefox:
		return "https://addons.mozilla.org/firefox/extensions/"
	case Edge:
		return "https://microsoftedge.microsoft.com/addons/"
	}
	return "https://chromewebstore.google.com/"
}
