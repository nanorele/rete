//go:build !windows

package browser

import (
	"os"
	"path/filepath"
	"testing"

	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
	"rete/internal/browser/netlog"
	"rete/internal/browser/prefs"
	"rete/internal/browser/profile"
	"rete/internal/persist"
	"rete/pkg/har"
)

func TestProfileFilesAreForTheirOwnerOnly(t *testing.T) {
	root := t.TempDir()
	persist.SetConfigOverride(root)
	t.Cleanup(func() { persist.SetConfigOverride("") })

	p := profile.Profile{ID: "p1", Engine: engine.Chrome}
	journal := netlog.New(profile.JournalPath(p.ID))
	journal.Finish(journal.Add(har.Entry{Request: har.Request{Method: "GET", URL: "https://example.com/"}}))
	journal.Close()
	logPath := enableTestLog(t, profile.Dir())
	logLine("checked")
	data := profile.DataDir(p.ID, p.Engine)
	if err := prefs.WriteChromium(data, p); err != nil {
		t.Fatal(err)
	}
	s := newTestSession(t, nil)
	s.Profile = profile.Profile{ID: "p2", Engine: engine.Firefox, NoBlocker: true}
	s.dir = profile.DataDir("p2", engine.Firefox)
	if _, err := newFirefoxDriver(s).prepare(); err != nil {
		t.Fatal(err)
	}

	err := filepath.Walk(profile.Dir(), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is %v: other users of this computer can read what the profile browsed", path, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, must := range []string{profile.JournalPath(p.ID), logPath, filepath.Join(data, "Default", "Preferences"), filepath.Join(s.dir, "user.js")} {
		if _, err := os.Stat(must); err != nil {
			t.Errorf("%s was not written: %v", must, err)
		}
	}
}

func newTestHost(*testing.T) embed.Host { return embed.Host{} }

type frameWatch struct{ notes []string }

func watchFrames(func() int, uintptr) *frameWatch { return &frameWatch{} }

func (w *frameWatch) finish() (samples, onScreen, taskbar int64) { return 0, 0, 0 }
