//go:build !linux

package mitm

import "rete/pkg/elevate"

func IsAdmin() bool {
	return elevate.IsElevated()
}
