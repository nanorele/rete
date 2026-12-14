//go:build windows

package mitm

import (
	"testing"
)

func TestFirefoxEnterpriseRootsEnabledReadsRegistry(t *testing.T) {

	_ = FirefoxEnterpriseRootsEnabled()
}
