// Package osopen hands files and folders to the system's file manager.
package osopen

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// Folder shows a folder in the file manager, creating it first if nothing
// was ever put there.
func Folder(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		return start("explorer.exe", filepath.FromSlash(dir))
	case "darwin":
		return start("open", dir)
	}
	return start("xdg-open", dir)
}

// Reveal shows the folder a file is in, with the file selected where the
// file manager can do that.
func Reveal(path string) error {
	switch runtime.GOOS {
	case "windows":
		return revealWindows(filepath.FromSlash(path))
	case "darwin":
		return start("open", "-R", path)
	}
	if revealNative(path) {
		return nil
	}
	return start("xdg-open", filepath.Dir(path))
}

func Open(target string) error {
	switch runtime.GOOS {
	case "windows":
		return start("cmd", "/c", "start", "", target)
	case "darwin":
		return start("open", target)
	}
	return start("xdg-open", target)
}
