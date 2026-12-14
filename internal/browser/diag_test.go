package browser

import (
	"path/filepath"
	"testing"

	"rete/pkg/debuglog"
)

func enableTestLog(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, debuglog.FileName)
	debuglog.Enable(path)
	t.Cleanup(debuglog.Disable)
	return path
}
