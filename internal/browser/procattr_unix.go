//go:build !windows && !linux

package browser

import "syscall"

func browserProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
