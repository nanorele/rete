package persist

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func writeLegacyTree(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "collections", "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte(`{"a":1}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "collections", "sub", "c.json"), []byte(`[]`), 0644); err != nil {
		t.Fatal(err)
	}
}

func assertMigrated(t *testing.T, oldDir, newDir string) {
	t.Helper()
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("legacy dir still present: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(newDir, "state.json"))
	if err != nil || string(got) != `{"a":1}` {
		t.Fatalf("state.json = %q, %v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(newDir, "collections", "sub", "c.json"))
	if err != nil || string(got) != `[]` {
		t.Fatalf("nested file = %q, %v", got, err)
	}
}

func TestMigrateLegacyConfigDirRename(t *testing.T) {
	base := t.TempDir()
	oldDir := filepath.Join(base, legacyAppDirName)
	newDir := filepath.Join(base, appDirName)
	writeLegacyTree(t, oldDir)
	if err := migrateLegacyConfigDir(oldDir, newDir); err != nil {
		t.Fatal(err)
	}
	assertMigrated(t, oldDir, newDir)
}

func TestMigrateLegacyConfigDirIntoEmptyNewDir(t *testing.T) {
	base := t.TempDir()
	oldDir := filepath.Join(base, legacyAppDirName)
	newDir := filepath.Join(base, appDirName)
	writeLegacyTree(t, oldDir)
	if err := os.MkdirAll(newDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := migrateLegacyConfigDir(oldDir, newDir); err != nil {
		t.Fatal(err)
	}
	assertMigrated(t, oldDir, newDir)
}

func TestMigrateLegacyConfigDirKeepsPopulatedNewDir(t *testing.T) {
	base := t.TempDir()
	oldDir := filepath.Join(base, legacyAppDirName)
	newDir := filepath.Join(base, appDirName)
	writeLegacyTree(t, oldDir)
	if err := os.MkdirAll(newDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, "state.json"), []byte(`{"b":2}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := migrateLegacyConfigDir(oldDir, newDir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(newDir, "state.json"))
	if err != nil || string(got) != `{"b":2}` {
		t.Fatalf("new state.json overwritten: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "state.json")); err != nil {
		t.Fatalf("legacy dir must be left untouched: %v", err)
	}
}

func TestMigrateLegacyConfigDirNoLegacy(t *testing.T) {
	base := t.TempDir()
	oldDir := filepath.Join(base, legacyAppDirName)
	newDir := filepath.Join(base, appDirName)
	if err := migrateLegacyConfigDir(oldDir, newDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(newDir); !os.IsNotExist(err) {
		t.Fatalf("new dir must not be created by migration: %v", err)
	}
}

func TestCopyDirFallback(t *testing.T) {
	base := t.TempDir()
	oldDir := filepath.Join(base, legacyAppDirName)
	newDir := filepath.Join(base, appDirName)
	writeLegacyTree(t, oldDir)
	if err := copyDir(oldDir, newDir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(oldDir); err != nil {
		t.Fatal(err)
	}
	assertMigrated(t, oldDir, newDir)
}

func TestAtomicWriteFileSurvivesConcurrentReader(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	if err := os.WriteFile(p, []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	stop := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			mu.Lock()
			s := stop
			mu.Unlock()
			if s {
				return
			}
			_, _ = os.ReadFile(p)
		}
	}()

	const n = 200
	fails := 0
	for i := 0; i < n; i++ {
		if err := AtomicWriteFile(p, []byte(`{"a":2}`)); err != nil {
			fails++
		}
	}
	mu.Lock()
	stop = true
	mu.Unlock()
	<-done

	if fails > 0 {
		t.Errorf("AtomicWriteFile failed %d/%d times under a concurrent reader; the rename must be retried", fails, n)
	}
}

func TestRenameWithRetryMissingSource(t *testing.T) {
	dir := t.TempDir()
	err := renameWithRetry(filepath.Join(dir, "nope"), filepath.Join(dir, "dst"))
	if err == nil {
		t.Fatal("renaming a missing source must fail")
	}
	if !os.IsNotExist(err) {
		t.Errorf("err = %v, want a not-exist error returned without retrying", err)
	}
}

func TestConfigOverrideConcurrentWithReaders(t *testing.T) {
	orig := ConfigDir()
	t.Cleanup(func() { SetConfigOverride("") })

	dir := t.TempDir()
	var wg sync.WaitGroup
	stop := make(chan struct{})

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = StateFilePath()
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		SetConfigOverride(dir)
		SetConfigOverride("")
	}
	close(stop)
	wg.Wait()

	SetConfigOverride("")
	if got := ConfigDir(); got != orig {
		t.Errorf("ConfigDir after clearing override = %q, want %q", got, orig)
	}
}

func TestDerivedPaths(t *testing.T) {
	dir := setupTempConfig(t)
	cases := []struct {
		name  string
		got   string
		want  string
		isDir bool
	}{
		{"StateFilePath", StateFilePath(), filepath.Join(dir, "state.json"), false},
		{"NetlimitConfigPath", NetlimitConfigPath(), filepath.Join(dir, "netlimit.json"), false},
		{"NetlimitMarkerPath", NetlimitMarkerPath(), filepath.Join(dir, "netlimit.active"), false},
		{"CollectionsDir", CollectionsDir(), filepath.Join(dir, "collections"), true},
		{"EnvironmentsDir", EnvironmentsDir(), filepath.Join(dir, "environments"), true},
		{"MITMDir", MITMDir(), filepath.Join(dir, "mitm"), true},
		{"FlowsDir", FlowsDir(), filepath.Join(dir, "flows"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Errorf("got %q want %q", c.got, c.want)
			}
			if c.isDir {
				info, err := os.Stat(c.got)
				if err != nil || !info.IsDir() {
					t.Errorf("directory not created: %v", err)
				}
			}
		})
	}
}

func TestAtomicWriteFileErrors(t *testing.T) {
	dir := t.TempDir()

	fileBlocker := filepath.Join(dir, "afile")
	if err := os.WriteFile(fileBlocker, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	dirTarget := filepath.Join(dir, "adir")
	if err := os.MkdirAll(dirTarget, 0755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
	}{
		{"parent is a file", filepath.Join(fileBlocker, "sub", "x.json")},
		{"target is a directory", dirTarget},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := AtomicWriteFile(c.path, []byte("data")); err == nil {
				t.Errorf("expected error for %q", c.path)
			}
		})
	}

	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file after failure: %s", e.Name())
		}
	}
}

func TestAtomicWriteFileEmptyData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.json")
	if err := AtomicWriteFile(path, nil); err != nil {
		t.Fatalf("AtomicWriteFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("got %q want empty", got)
	}
}

func TestAtomicWriteFileConcurrentWritersNeverYieldPartialData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	payloads := [][]byte{
		[]byte(strings.Repeat("a", 4096)),
		[]byte(strings.Repeat("b", 4096)),
		[]byte(strings.Repeat("c", 4096)),
		[]byte(strings.Repeat("d", 4096)),
	}
	if err := AtomicWriteFile(path, payloads[0]); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, failed := 0, 0
	for i := 0; i < len(payloads); i++ {
		for rep := 0; rep < 20; rep++ {
			wg.Add(1)
			go func(p []byte) {
				defer wg.Done()
				err := AtomicWriteFile(path, p)
				mu.Lock()
				if err != nil {
					failed++
				} else {
					ok++
				}
				mu.Unlock()
			}(payloads[i])
		}
	}

	readerDone := make(chan struct{})
	var readErr error
	go func() {
		defer close(readerDone)
		for i := 0; i < 500; i++ {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			if len(data) != 4096 {
				readErr = errors.New("partial read of a concurrently rewritten file")
				return
			}
			if strings.Count(string(data), string(data[0])) != len(data) {
				readErr = errors.New("torn write: mixed payload bytes")
				return
			}
		}
	}()

	wg.Wait()
	<-readerDone

	if readErr != nil {
		t.Errorf("reader: %v", readErr)
	}
	if ok == 0 {
		t.Errorf("no concurrent write succeeded (%d failed)", failed)
	}

	final, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("final read: %v", err)
	}
	if len(final) != 4096 || strings.Count(string(final), string(final[0])) != len(final) {
		t.Errorf("final file is not exactly one payload (len %d)", len(final))
	}

	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file: %s", e.Name())
		}
	}
}

func TestNewRandomIDUnique(t *testing.T) {
	seen := make(map[string]bool, 512)
	for i := 0; i < 512; i++ {
		id := NewRandomID()
		if len(id) != 32 {
			t.Fatalf("len = %d", len(id))
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestSetConfigOverrideAndPaths(t *testing.T) {
	dir := setupTempConfig(t)

	if got := ConfigDir(); got != dir {
		t.Errorf("ConfigDir = %q want %q", got, dir)
	}
	if got, want := StateFilePath(), filepath.Join(dir, "state.json"); got != want {
		t.Errorf("StateFilePath = %q want %q", got, want)
	}

	colDir := CollectionsDir()
	if colDir != filepath.Join(dir, "collections") {
		t.Errorf("CollectionsDir = %q", colDir)
	}
	if info, err := os.Stat(colDir); err != nil || !info.IsDir() {
		t.Errorf("CollectionsDir not created: %v", err)
	}

	envDir := EnvironmentsDir()
	if envDir != filepath.Join(dir, "environments") {
		t.Errorf("EnvironmentsDir = %q", envDir)
	}
	if info, err := os.Stat(envDir); err != nil || !info.IsDir() {
		t.Errorf("EnvironmentsDir not created: %v", err)
	}

	mitmDir := MITMDir()
	if mitmDir != filepath.Join(dir, "mitm") {
		t.Errorf("MITMDir = %q", mitmDir)
	}
	if info, err := os.Stat(mitmDir); err != nil || !info.IsDir() {
		t.Errorf("MITMDir not created: %v", err)
	}
}

func TestConfigOverrideEmptyFallsBackToUserDir(t *testing.T) {
	SetConfigOverride("")
	t.Cleanup(func() { SetConfigOverride("") })
	got := ConfigDir()
	if got == "" {
		t.Errorf("ConfigDir returned empty string")
	}
	if !strings.HasSuffix(filepath.ToSlash(got), "/rete") {
		t.Errorf("ConfigDir = %q, want suffix /rete", got)
	}
}

func TestAtomicWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "file.txt")
	data := []byte("hello world")
	if err := AtomicWriteFile(path, data); err != nil {
		t.Fatalf("AtomicWriteFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("content mismatch: %q", got)
	}

	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file: %s", e.Name())
		}
	}
}

func TestAtomicWriteFileOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := AtomicWriteFile(path, []byte("v1")); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWriteFile(path, []byte("v2")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "v2" {
		t.Errorf("got %q want v2", got)
	}
}

func TestAtomicWriteFileMkdirError(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte{}, 0644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(blocker, "sub", "file.txt")
	if err := AtomicWriteFile(path, []byte("x")); err == nil {
		t.Errorf("expected error when MkdirAll fails")
	}
}

func TestNewRandomID(t *testing.T) {
	id := NewRandomID()
	if len(id) != 32 {
		t.Errorf("NewRandomID len = %d, want 32", len(id))
	}
	id2 := NewRandomID()
	if id == id2 {
		t.Errorf("NewRandomID not random")
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			t.Errorf("non-hex char in id: %q", id)
			break
		}
	}
}

func isolateUserDirs(t *testing.T) (cwd, tmp string) {
	t.Helper()
	cwd, tmp = t.TempDir(), t.TempDir()
	SetConfigOverride("")
	t.Cleanup(func() { SetConfigOverride("") })
	t.Chdir(cwd)
	for _, name := range []string{"AppData", "HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(name, "")
	}
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, tmp)
	}
	return cwd, tmp
}

func TestConfigDirNeverFallsBackToTheWorkingDirectory(t *testing.T) {
	cwd, tmp := isolateUserDirs(t)

	got := ConfigDir()
	if !filepath.IsAbs(got) {
		t.Fatalf("ConfigDir = %q, a relative path resolves against the working directory", got)
	}
	if rel, err := filepath.Rel(cwd, got); err == nil && !strings.HasPrefix(rel, "..") {
		t.Errorf("ConfigDir = %q lies inside the working directory %q", got, cwd)
	}
	entries, err := os.ReadDir(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("ConfigDir created %q inside the working directory", entries[0].Name())
	}
	if rel, err := filepath.Rel(tmp, got); err != nil || strings.HasPrefix(rel, "..") {
		t.Errorf("ConfigDir = %q, want it under the temp dir %q", got, tmp)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Errorf("fallback config dir not created: %v", err)
	}
	if ConfigDirErr() == nil {
		t.Error("ConfigDirErr must report that the user config dir is unavailable")
	}
}

func TestConfigDirFallbackDoesNotMigrateLegacyData(t *testing.T) {
	cwd, tmp := isolateUserDirs(t)
	for _, base := range []string{cwd, tmp} {
		if err := os.MkdirAll(filepath.Join(base, legacyAppDirName), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, legacyAppDirName, "state.json"), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	migrateLegacyOnce = sync.Once{}
	t.Cleanup(func() { migrateLegacyOnce.Do(func() {}) })

	ConfigDir()
	for _, base := range []string{cwd, tmp} {
		if _, err := os.Stat(filepath.Join(base, legacyAppDirName, "state.json")); err != nil {
			t.Errorf("legacy dir next to the fallback location was migrated away from %q: %v", base, err)
		}
	}
}

func TestConfigDirErrNilWhenOverriddenOrAvailable(t *testing.T) {
	setupTempConfig(t)
	if err := ConfigDirErr(); err != nil {
		t.Errorf("ConfigDirErr with an override = %v", err)
	}
}
