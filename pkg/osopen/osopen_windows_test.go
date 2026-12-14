//go:build windows

package osopen

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRevealQuotesThePathForExplorer(t *testing.T) {
	for _, path := range []string{
		`C:\Users\me\Downloads\report.har`,
		`C:\Users\me\Downloads\a,b\report,final.har`,
		`C:\Users\me\My Documents\a, b.har`,
		`\\server\share\x;y=z.har`,
	} {
		line := revealCommandLine(path)
		const head = "explorer.exe /select,"
		if !strings.HasPrefix(line, head) {
			t.Fatalf("command line %q does not start with %q", line, head)
		}
		if arg := line[len(head):]; arg != `"`+path+`"` {
			t.Errorf("explorer is given %s after /select, for %s: it splits its arguments at commas, so the path has to arrive as one quoted piece", arg, path)
		}
	}
	if got, want := revealCommandLine(`C:\Users\me\a,b\`), `explorer.exe /select,"C:\Users\me\a,b"`; got != want {
		t.Errorf("a folder path ending in a backslash gives %s, want %s: the backslash would swallow the closing quote", got, want)
	}
	if got := revealCommandLine(`C:\a" /root,"C:\Windows`); strings.Count(got, `"`) != 2 {
		t.Errorf("a quote inside the path reaches explorer as more arguments: %s", got)
	}
}

type shellCall struct {
	verb   string
	target string
}

func recordShellExecute(t *testing.T, codes ...uintptr) *[]shellCall {
	t.Helper()
	var calls []shellCall
	old := shellExecute
	shellExecute = func(verb, target string) (uintptr, error) {
		calls = append(calls, shellCall{verb, target})
		code := uintptr(42)
		if n := len(calls) - 1; n < len(codes) {
			code = codes[n]
		}
		if code <= shellExecuteOK {
			return code, syscall.Errno(code)
		}
		return code, nil
	}
	t.Cleanup(func() { shellExecute = old })
	return &calls
}

func TestOpenWindowsDoesNotUseCmd(t *testing.T) {
	for _, target := range []string{
		`C:\stub\a&calc&.json`,
		`C:\stub\p%PATH%.txt`,
		`C:\stub\c^d.txt`,
		`C:\stub\a|b>c<d.txt`,
		`C:\stub dir\x%USERNAME%&y.json`,
		`https://example.com/issues/new?a=1&b=%20c`,
	} {
		calls := recordShellExecute(t)
		if err := Open(target); err != nil {
			t.Fatalf("Open(%s): %v", target, err)
		}
		if len(*calls) != 1 {
			t.Fatalf("Open(%s) made %d shell calls, want 1", target, len(*calls))
		}
		got := (*calls)[0]
		if got.verb != "open" || got.target != target {
			t.Errorf("Open(%s) asked the shell to %s %s: the target has to arrive byte for byte as one parameter, with no command interpreter in between", target, got.verb, got.target)
		}
	}
}

func TestOpenWindowsOffersAProgramChoiceWhenNothingIsAssociated(t *testing.T) {
	const target = `C:\stub\body.unknownext`
	calls := recordShellExecute(t, shellExecuteNoAssoc, 42)
	if err := Open(target); err != nil {
		t.Fatalf("Open: %v", err)
	}
	want := []shellCall{{"open", target}, {"openas", target}}
	if len(*calls) != len(want) || (*calls)[0] != want[0] || (*calls)[1] != want[1] {
		t.Errorf("shell calls = %+v, want %+v", *calls, want)
	}
}

func TestOpenWindowsReportsAShellFailure(t *testing.T) {
	calls := recordShellExecute(t, 2)
	err := Open(`C:\stub\missing.json`)
	if err != syscall.ERROR_FILE_NOT_FOUND {
		t.Errorf("Open of a missing file returned %v, want %v", err, syscall.ERROR_FILE_NOT_FOUND)
	}
	if len(*calls) != 1 {
		t.Errorf("a missing file made %d shell calls, want 1", len(*calls))
	}
}

func TestFolderGivesTheShellACommaPathInOnePiece(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a,b", "c")
	calls := recordShellExecute(t)
	if err := Folder(filepath.ToSlash(dir)); err != nil {
		t.Fatalf("Folder: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("Folder made %d shell calls, want 1", len(*calls))
	}
	if got := (*calls)[0]; got.verb != "open" || got.target != dir {
		t.Errorf("Folder asked the shell to %s %s, want open %s in one piece", got.verb, got.target, dir)
	}
}
