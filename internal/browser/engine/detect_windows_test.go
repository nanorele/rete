//go:build windows

package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserIsNeverLookedUpInTheCurrentFolder(t *testing.T) {
	dir := t.TempDir()
	rel := filepath.Join("Vendor", "Browser", "Application", "browser.exe")
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte("not a browser"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if got := firstExisting([]string{"", filepath.Join("", "Vendor", "Browser", "Application", "browser.exe")}); got != "" {
		t.Fatalf("with %%ProgramFiles%% unset the browser was found at the relative path %q, that is, in whatever folder the application was started from", got)
	}
	abs := filepath.Join(dir, rel)
	if got := firstExisting([]string{abs}); got != abs {
		t.Fatalf("firstExisting(%q) = %q", abs, got)
	}
}
