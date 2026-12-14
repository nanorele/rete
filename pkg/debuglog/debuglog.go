package debuglog

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	FileName = "debug.log"
	maxSize  = 512 << 10
)

var (
	mu   sync.Mutex
	path atomic.Pointer[string]
)

func Enable(file string) {
	if file == "" {
		path.Store(nil)
		return
	}
	path.Store(&file)
}

func Disable() { path.Store(nil) }

func Enabled() bool { return path.Load() != nil }

func Path() string {
	if p := path.Load(); p != nil {
		return *p
	}
	return ""
}

func Print(parts ...string) {
	p := path.Load()
	if p == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if st, err := os.Stat(*p); err == nil && st.Size() > maxSize {
		_ = os.Rename(*p, *p+".old")
	}
	if err := os.MkdirAll(filepath.Dir(*p), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(*p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	var b strings.Builder
	b.WriteString(time.Now().Format("2006-01-02 15:04:05.000"))
	b.WriteByte(' ')
	for _, s := range parts {
		b.WriteString(s)
	}
	b.WriteByte('\n')
	_, _ = f.WriteString(b.String())
}

func Err(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

type writer struct{}

func (writer) Write(p []byte) (int, error) {
	Print(strings.TrimRight(string(p), "\r\n"))
	return len(p), nil
}

func Writer() io.Writer { return writer{} }
