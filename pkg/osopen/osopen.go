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

func Folder(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return openFolder(dir)
}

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
	return openTarget(target)
}
