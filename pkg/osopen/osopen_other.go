//go:build !windows

package osopen

import "runtime"

func revealWindows(path string) error {
	return start("explorer.exe", "/select,", path)
}

func openFolder(dir string) error {
	return openTarget(dir)
}

func openTarget(target string) error {
	if runtime.GOOS == "darwin" {
		return start("open", target)
	}
	return start("xdg-open", target)
}
