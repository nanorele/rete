//go:build !windows

package browser

import (
	"os"
	"path/filepath"
	"testing"

	"rete/internal/persist"
)

func TestProfileFilesAreForTheirOwnerOnly(t *testing.T) {
	root := t.TempDir()
	persist.SetConfigOverride(root)
	t.Cleanup(func() { persist.SetConfigOverride("") })

	p := Profile{ID: "p1", Engine: EngineChrome}
	journal := NewNetLog(JournalPath(p.ID))
	journal.Finish(journal.Add(entryFor("https://example.com/")))
	journal.Close()
	Logf("checked")
	data := DataDir(p.ID, p.Engine)
	if err := writeChromiumPrefs(data, p); err != nil {
		t.Fatal(err)
	}
	s := newTestSession(t, nil)
	s.Profile = Profile{ID: "p2", Engine: EngineFirefox, NoBlocker: true}
	s.dir = DataDir("p2", EngineFirefox)
	if _, err := newFirefoxDriver(s).prepare(); err != nil {
		t.Fatal(err)
	}

	err := filepath.Walk(Dir(), func(path string, info os.FileInfo, err error) error {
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
	for _, must := range []string{JournalPath(p.ID), DiagPath(), filepath.Join(data, "Default", "Preferences"), filepath.Join(s.dir, "user.js")} {
		if _, err := os.Stat(must); err != nil {
			t.Errorf("%s was not written: %v", must, err)
		}
	}
}
