//go:build !windows

package osopen

func revealWindows(path string) error {
	return start("explorer.exe", "/select,", path)
}
