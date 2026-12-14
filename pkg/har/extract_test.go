package har

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestItoa(t *testing.T) {
	cases := map[int]string{0: "0", 1: "1", 9: "9", 10: "10", 1234567890: "1234567890"}
	for in, want := range cases {
		if got := itoa(in); got != want {
			t.Errorf("itoa(%d) = %q, want %q", in, got, want)
		}
	}
}

func urlResources(urls ...string) []Resource {
	out := make([]Resource, len(urls))
	for i, u := range urls {
		out[i] = Resource{URL: u, ZipPath: ZipPath(u, "text/plain"), Body: []byte("body-" + itoa(i))}
	}
	return out
}

func assertConsistentPaths(t *testing.T, res []Resource) {
	t.Helper()
	files := map[string]string{}
	for _, r := range res {
		key := strings.ToLower(r.ZipPath)
		if prev, dup := files[key]; dup {
			t.Errorf("paths %q and %q collide on a case-insensitive filesystem", prev, r.ZipPath)
		}
		files[key] = r.ZipPath
	}
	for _, r := range res {
		for dir := path.Dir(strings.ToLower(r.ZipPath)); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if file, clash := files[dir]; clash {
				t.Errorf("file %q is also needed as a directory for %q", file, r.ZipPath)
			}
		}
	}
}

func TestDedupePathsResolvesFileDirConflict(t *testing.T) {
	orders := [][]string{
		{"https://example.com/api", "https://example.com/api/users"},
		{"https://example.com/api/users", "https://example.com/api"},
		{"https://example.com/api", "https://example.com/api/index", "https://example.com/api/"},
		{"https://example.com/API", "https://example.com/api/users/1", "https://example.com/api/users"},
	}
	for _, urls := range orders {
		got := dedupePaths(urlResources(urls...))
		if len(got) != len(urls) {
			t.Fatalf("%v: %d resources out, want %d", urls, len(got), len(urls))
		}
		assertConsistentPaths(t, got)
	}
	got := dedupePaths(urlResources("https://example.com/api", "https://example.com/api/users"))
	if got[0].ZipPath != "example.com/api/index" || got[1].ZipPath != "example.com/api/users" {
		t.Errorf("paths = %q, %q; want the file moved under its directory as index", got[0].ZipPath, got[1].ZipPath)
	}
}

func TestDedupePathsCaseInsensitive(t *testing.T) {
	got := dedupePaths(urlResources("https://example.com/App.js", "https://example.com/app.js", "https://EXAMPLE.com/APP.JS"))
	assertConsistentPaths(t, got)
	if got[0].ZipPath != "example.com/App.js" {
		t.Errorf("the first resource must keep its name, got %q", got[0].ZipPath)
	}
}

func TestDedupePathsSuffixDoesNotCollideWithExisting(t *testing.T) {
	orders := [][]string{
		{"h/a.js", "h/a.js", "h/a-1.js"},
		{"h/a-1.js", "h/a.js", "h/a.js"},
		{"h/a.js", "h/a.js", "h/a.js", "h/a-1.js", "h/a-2.js", "h/A-3.JS"},
		{"h/a", "h/a", "h/a-1/x"},
	}
	for _, paths := range orders {
		res := make([]Resource, len(paths))
		for i, p := range paths {
			res[i] = Resource{ZipPath: p}
		}
		assertConsistentPaths(t, dedupePaths(res))
	}
	res := dedupePaths([]Resource{{ZipPath: "h/a.js"}, {ZipPath: "h/a.js"}, {ZipPath: "h/a-1.js"}})
	if res[0].ZipPath != "h/a.js" || res[1].ZipPath != "h/a-2.js" || res[2].ZipPath != "h/a-1.js" {
		t.Errorf("paths = %q %q %q, want a.js a-2.js a-1.js", res[0].ZipPath, res[1].ZipPath, res[2].ZipPath)
	}
}

func TestDedupePathsLeavesInputUntouched(t *testing.T) {
	in := []Resource{{ZipPath: "h/a.js"}, {ZipPath: "h/a.js"}, {ZipPath: ""}}
	out := dedupePaths(in)
	if in[1].ZipPath != "h/a.js" {
		t.Errorf("input was modified: %q", in[1].ZipPath)
	}
	if out[2].ZipPath != "" {
		t.Errorf("an empty path must stay empty for the writers to skip, got %q", out[2].ZipPath)
	}
}

func TestWriteZipHasNoFileDirConflicts(t *testing.T) {
	res := urlResources(
		"https://example.com/api",
		"https://example.com/api/users",
		"https://example.com/App.js",
		"https://example.com/app.js",
		"https://example.com/a.js",
		"https://example.com/a.js",
		"https://example.com/a-1.js",
	)
	var buf bytes.Buffer
	n, err := WriteZip(&buf, res)
	if err != nil || n != len(res) {
		t.Fatalf("WriteZip wrote %d of %d: %v", n, len(res), err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var entries []Resource
	for _, f := range zr.File {
		entries = append(entries, Resource{ZipPath: f.Name})
	}
	if len(entries) != len(res) {
		t.Fatalf("archive has %d entries, want %d", len(entries), len(res))
	}
	assertConsistentPaths(t, entries)
}

func TestWriteDirOSKeepsEveryResourceOnRealFilesystem(t *testing.T) {
	res := urlResources(
		"https://example.com/api",
		"https://example.com/api/users",
		"https://example.com/App.js",
		"https://example.com/app.js",
		"https://example.com/a.js",
		"https://example.com/a.js",
		"https://example.com/a-1.js",
		"https://example.com/con",
		"https://example.com/nul.txt",
		"https://example.com/trailing.",
	)
	dir := t.TempDir()
	n, err := WriteDirOS(dir, res)
	if err != nil || n != len(res) {
		t.Fatalf("WriteDirOS wrote %d of %d: %v", n, len(res), err)
	}
	var bodies []string
	werr := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, rerr := os.ReadFile(p)
		bodies = append(bodies, string(b))
		return rerr
	})
	if werr != nil {
		t.Fatal(werr)
	}
	sort.Strings(bodies)
	want := make([]string, len(res))
	for i, r := range res {
		want[i] = string(r.Body)
	}
	sort.Strings(want)
	if strings.Join(bodies, ",") != strings.Join(want, ",") {
		t.Errorf("files on disk hold %v, want every resource body %v", bodies, want)
	}
}

func TestSanitizeSegmentWindowsReservedNamesAndTrailingDots(t *testing.T) {
	cases := map[string]string{
		"con":         "_con",
		"NUL":         "_NUL",
		"aux.txt":     "_aux.txt",
		"Com1":        "_Com1",
		"lpt9.tar":    "_lpt9.tar",
		"com0":        "_com0",
		"console":     "console",
		"conx.txt":    "conx.txt",
		"name.":       "name",
		"name. . ":    "name",
		"...":         "_",
		" ":           "_",
		"a\tb\x00c":   "a_b_c",
		"plain.js":    "plain.js",
		"con .txt":    "_con .txt",
		"example.com": "example.com",
	}
	for in, want := range cases {
		if got := sanitizeSegment(in); got != want {
			t.Errorf("sanitizeSegment(%q) = %q, want %q", in, got, want)
		}
	}
	long := sanitizeSegment(strings.Repeat("z", 149) + ". tail")
	if len(long) > 150 || strings.HasSuffix(long, ".") || strings.HasSuffix(long, " ") {
		t.Errorf("truncated segment = %q (len %d), must not end in a dot or space", long, len(long))
	}
}

func TestWriteDirReturnsFirstError(t *testing.T) {
	first := errors.New("disk is full")
	calls := 0
	n, err := WriteDir("/stub/out", []Resource{{ZipPath: "h/a.js"}, {ZipPath: "h/b.js"}},
		func(string) error { return nil },
		func(string, []byte) error {
			calls++
			if calls == 1 {
				return first
			}
			return os.ErrPermission
		},
	)
	if n != 0 || !errors.Is(err, first) {
		t.Fatalf("WriteDir = (%d, %v), want (0, %v)", n, err, first)
	}
	n, err = WriteDir("/stub/out", []Resource{{ZipPath: "h/a.js"}},
		func(string) error { return os.ErrPermission },
		func(string, []byte) error { return nil },
	)
	if n != 0 || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("WriteDir with failing mkdir = (%d, %v), want (0, permission error)", n, err)
	}
}

func TestWriteDirPartialFailureReportsCount(t *testing.T) {
	res := []Resource{{ZipPath: "h/good1.js"}, {ZipPath: "h/bad.js"}, {ZipPath: "h/good2.js"}}
	var written []string
	n, err := WriteDir("/stub/out", res,
		func(string) error { return nil },
		func(p string, _ []byte) error {
			if strings.Contains(p, "bad.js") {
				return os.ErrPermission
			}
			written = append(written, filepath.ToSlash(p))
			return nil
		},
	)
	if n != 2 || len(written) != 2 {
		t.Fatalf("wrote %d (%v), want the 2 good files", n, written)
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("err = %v, want the write failure to be reported", err)
	}
	if n, err := WriteDir("/stub/out", res, func(string) error { return nil }, func(string, []byte) error { return nil }); n != 3 || err != nil {
		t.Fatalf("clean run = (%d, %v), want (3, nil)", n, err)
	}
}
