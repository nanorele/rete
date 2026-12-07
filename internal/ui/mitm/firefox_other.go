//go:build !windows && !linux

package mitm

func FirefoxEnterpriseRootsEnabled() bool { return false }
