//go:build windows

package elevate

import (
	"strings"
	"testing"
)

func TestQuoteArg(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain word", "server", "server"},
		{"dash and underscore", "a-b_c", "a-b_c"},
		{"empty string", "", `""`},
		{"flag", "--elevated", "--elevated"},
		{"path without spaces", `C:\tools\app.exe`, `C:\tools\app.exe`},
		{"trailing backslash without spaces", `C:\tools\`, `C:\tools\`},
		{"space", "hello world", `"hello world"`},
		{"tab", "a\tb", "\"a\tb\""},
		{"newline", "a\nb", "\"a\nb\""},
		{"vertical tab", "a\vb", "\"a\vb\""},
		{"embedded quote", `a"b`, `"a\"b"`},
		{"backslash before quote is doubled", `a\"b`, `"a\\\"b"`},
		{"two backslashes before quote", `a\\"b`, `"a\\\\\"b"`},
		{"path with spaces and trailing backslash", `C:\my dir\`, `"C:\my dir\\"`},
		{"path with spaces", `C:\Stub Dir\app.exe`, `"C:\Stub Dir\app.exe"`},
		{"interior backslash with space", `a\ b`, `"a\ b"`},
		{"only a quote", `"`, `"\""`},
		{"only backslashes with space", `\\ `, `"\\ "`},
		{"unicode passes through", "прокси", "прокси"},
		{"unicode with space", "про кси", `"про кси"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := quoteArg(tt.in); got != tt.want {
				t.Fatalf("quoteArg(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestJoinCmdLine(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"nil", nil, ""},
		{"empty slice", []string{}, ""},
		{"single plain", []string{"a"}, "a"},
		{"single empty arg", []string{""}, `""`},
		{"two plain", []string{"a", "b"}, "a b"},
		{"quoted middle", []string{"a", "b c", "d"}, `a "b c" d`},
		{"quote inside arg", []string{"a", "b c", `d"e`}, `a "b c" "d\"e"`},
		{"path argument", []string{"--file", `C:\Stub Dir\x.txt`}, `--file "C:\Stub Dir\x.txt"`},
		{"empty among plain", []string{"a", "", "b"}, `a "" b`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := joinCmdLine(tt.args)
			if got != tt.want {
				t.Fatalf("joinCmdLine(%q) = %q, want %q", tt.args, got, tt.want)
			}
			if strings.HasPrefix(got, " ") || strings.HasSuffix(got, " ") {
				t.Fatalf("stray space: %q", got)
			}
		})
	}
}

func TestIsElevatedIsCached(t *testing.T) {
	first := IsElevated()
	if second := IsElevated(); second != first {
		t.Fatalf("IsElevated returned %v then %v", first, second)
	}
}

func TestCanRelaunchOnWindows(t *testing.T) {
	if !CanRelaunch() {
		t.Fatal("expected true on Windows")
	}
}
