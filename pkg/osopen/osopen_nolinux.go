//go:build !linux

package osopen

func revealNative(string) bool { return false }
