//go:build windows

package osopen

import (
	"strings"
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
