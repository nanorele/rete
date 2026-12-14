//go:build !windows

package elevate

import (
	"errors"
	"os"
)

func IsElevated() bool {
	return os.Geteuid() == 0
}

func CanRelaunch() bool { return false }

func Relaunch([]string) error {
	return errors.New("relaunch as admin not implemented on this platform; please re-run with sudo or pkexec")
}
