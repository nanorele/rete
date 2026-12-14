//go:build !windows

package persist

const (
	PrivateDir  = 0o700
	PrivateFile = 0o600
)
