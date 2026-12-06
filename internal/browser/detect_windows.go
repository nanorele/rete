//go:build windows

package browser

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

type engineProbe struct {
	kind  EngineKind
	exe   string
	paths []string
}

func detectEngines() []Engine {
	pf := os.Getenv("ProgramFiles")
	pf86 := os.Getenv("ProgramFiles(x86)")
	local := os.Getenv("LOCALAPPDATA")
	probes := []engineProbe{
		{EngineChrome, "chrome.exe", []string{
			filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(pf86, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(local, "Google", "Chrome", "Application", "chrome.exe"),
		}},
		{EngineEdge, "msedge.exe", []string{
			filepath.Join(pf86, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(pf, "Microsoft", "Edge", "Application", "msedge.exe"),
		}},
		{EngineFirefox, "firefox.exe", []string{
			filepath.Join(pf, "Mozilla Firefox", "firefox.exe"),
			filepath.Join(pf86, "Mozilla Firefox", "firefox.exe"),
			filepath.Join(local, "Mozilla Firefox", "firefox.exe"),
		}},
	}
	var out []Engine
	for _, p := range probes {
		if path := firstExisting(append([]string{appPath(p.exe)}, p.paths...)); path != "" {
			out = append(out, Engine{Kind: p.kind, Path: path})
		}
	}
	return out
}

func firstExisting(paths []string) string {
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

func appPath(exe string) string {
	const key = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, key+exe, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("")
		_ = k.Close()
		if err == nil && v != "" {
			return v
		}
	}
	return ""
}
