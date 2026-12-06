//go:build !windows

package browser

import (
	"os"
	"os/exec"
	"runtime"
)

func detectEngines() []Engine {
	probes := []struct {
		kind  EngineKind
		names []string
		apps  []string
	}{
		{EngineChrome, []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"},
			[]string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"}},
		{EngineEdge, []string{"microsoft-edge", "microsoft-edge-stable"},
			[]string{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}},
		{EngineFirefox, []string{"firefox"},
			[]string{"/Applications/Firefox.app/Contents/MacOS/firefox"}},
	}
	var out []Engine
	for _, p := range probes {
		path := ""
		for _, n := range p.names {
			if found, err := exec.LookPath(n); err == nil {
				path = found
				break
			}
		}
		if path == "" && runtime.GOOS == "darwin" {
			for _, a := range p.apps {
				if fi, err := os.Stat(a); err == nil && !fi.IsDir() {
					path = a
					break
				}
			}
		}
		if path != "" {
			out = append(out, Engine{Kind: p.kind, Path: path})
		}
	}
	return out
}
