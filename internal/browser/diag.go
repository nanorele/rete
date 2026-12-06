package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The diagnostic log records how the browsers of the profiles come up and go
// away: launches, how long each step took, failures, exits. It is what makes
// a start that went wrong on somebody's computer explainable afterwards.
// Nothing about what is browsed goes into it: no addresses, no titles.

const (
	diagFile    = "explorer.log"
	diagMaxSize = 512 << 10
)

var diagMu sync.Mutex

// DiagPath is where the diagnostic log is kept.
func DiagPath() string { return filepath.Join(Dir(), diagFile) }

// Logf adds a line to the diagnostic log.
func Logf(format string, args ...any) {
	diagMu.Lock()
	defer diagMu.Unlock()
	path := DiagPath()
	if st, err := os.Stat(path); err == nil && st.Size() > diagMaxSize {
		// Kept small: the last run or two is what matters.
		_ = os.Rename(path, path+".old")
	}
	if err := os.MkdirAll(filepath.Dir(path), privateDir); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, privateFile)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), fmt.Sprintf(format, args...))
}

// tag names a session in the log: the engine and the start of the profile's
// identifier.
func (s *Session) tag() string {
	id := s.Profile.ID
	if len(id) > 6 {
		id = id[:6]
	}
	return string(s.Profile.Engine) + "/" + id
}
