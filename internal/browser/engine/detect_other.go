//go:build !windows

package engine

import (
	"os"
	"os/exec"
	"runtime"
)

func detectEngines() []Installed {
	probes := []struct {
		kind  Kind
		names []string
		apps  []string
	}{
		{Chrome, []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"},
			[]string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"}},
		{Edge, []string{"microsoft-edge", "microsoft-edge-stable"},
			[]string{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}},
		{Firefox, []string{"firefox"},
			[]string{"/Applications/Firefox.app/Contents/MacOS/firefox"}},
	}
	var out []Installed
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
			out = append(out, Installed{Kind: p.kind, Path: path})
		}
	}
	return out
}
