package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("RETE_LIVE_BROWSER") != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "rete-browser-test-")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		_ = os.Setenv(name, dir)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestConfigDirOfTheTestRunIsNotThePersonsOwn(t *testing.T) {
	if os.Getenv("RETE_LIVE_BROWSER") != "" {
		t.Skip("live runs isolate their data themselves")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Clean(os.TempDir())
	if !strings.HasPrefix(strings.ToLower(filepath.Clean(dir)), strings.ToLower(tmp)) {
		t.Fatalf("tests of this package write their diagnostic log and profiles under %s: it must be a temporary directory", dir)
	}
}
