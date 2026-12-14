//go:build windows

package osopen

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	shellExecuteOK      = 32
	shellExecuteNoAssoc = 31
)

var procShellExecute = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW")

var shellExecute = func(verb, target string) (uintptr, error) {
	verbPtr, err := windows.UTF16PtrFromString(verb)
	if err != nil {
		return 0, err
	}
	targetPtr, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return 0, err
	}
	code, _, callErr := procShellExecute.Call(0,
		uintptr(unsafe.Pointer(verbPtr)), uintptr(unsafe.Pointer(targetPtr)),
		0, 0, uintptr(windows.SW_SHOWNORMAL))
	if code > shellExecuteOK {
		return code, nil
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno != 0 {
		return code, errno
	}
	return code, syscall.Errno(code)
}

func shellOpen(target string) error {
	code, err := shellExecute("open", target)
	if code > shellExecuteOK {
		return nil
	}
	if code == shellExecuteNoAssoc {
		if code, retryErr := shellExecute("openas", target); code > shellExecuteOK {
			return nil
		} else if retryErr != nil {
			return retryErr
		}
	}
	if err == nil {
		err = syscall.EINVAL
	}
	return err
}

func openTarget(target string) error {
	return shellOpen(target)
}

func openFolder(dir string) error {
	return shellOpen(filepath.FromSlash(dir))
}

func revealCommandLine(path string) string {
	path = strings.ReplaceAll(path, `"`, "")
	if len(path) > 3 {
		path = strings.TrimRight(path, `\`)
	}
	return `explorer.exe /select,"` + path + `"`
}

func revealWindows(path string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: revealCommandLine(path)}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
