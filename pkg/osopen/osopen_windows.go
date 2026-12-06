//go:build windows

package osopen

import (
	"os/exec"
	"strings"
	"syscall"
)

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
