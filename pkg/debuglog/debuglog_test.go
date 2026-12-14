package debuglog

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrintWritesNothingWhileDisabled(t *testing.T) {
	Disable()
	file := filepath.Join(t.TempDir(), FileName)
	Print("nothing")
	_, _ = Writer().Write([]byte("nothing either\n"))
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("a disabled log must not create its file: %v", err)
	}
	if Enabled() || Path() != "" {
		t.Fatalf("Enabled = %v, Path = %q", Enabled(), Path())
	}
}

func TestPrintAppendsTimestampedLinesWhenEnabled(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sub", FileName)
	Enable(file)
	t.Cleanup(Disable)
	Print("first ", "line")
	_, _ = Writer().Write([]byte("second line\r\n"))
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], " first line") || !strings.HasSuffix(lines[1], " second line") {
		t.Fatalf("log = %q", data)
	}
}

func TestEnableWithEmptyPathDisables(t *testing.T) {
	Enable(filepath.Join(t.TempDir(), FileName))
	Enable("")
	if Enabled() {
		t.Fatal("an empty path must turn the log off")
	}
}

func TestPrintRotatesAnOversizedLog(t *testing.T) {
	file := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(file, make([]byte, maxSize+1), 0o600); err != nil {
		t.Fatal(err)
	}
	Enable(file)
	t.Cleanup(Disable)
	Print("fresh")
	if st, err := os.Stat(file + ".old"); err != nil || st.Size() != maxSize+1 {
		t.Fatalf("the oversized log must be kept aside: %v", err)
	}
	if data, _ := os.ReadFile(file); !strings.HasSuffix(string(data), " fresh\n") {
		t.Fatalf("log = %q", data)
	}
}

func TestErrTextOfNil(t *testing.T) {
	if Err(nil) != "<nil>" || Err(errors.New("boom")) != "boom" {
		t.Fatal("Err must render nil as <nil> and errors as their text")
	}
}
