package browser

import (
	"time"

	"rete/pkg/debuglog"
)

func logLine(parts ...string) { debuglog.Print(parts...) }

func errText(err error) string { return debuglog.Err(err) }

func since(t time.Time) string { return time.Since(t).Round(time.Millisecond).String() }

func (s *Session) tag() string {
	id := s.Profile.ID
	if len(id) > 6 {
		id = id[:6]
	}
	return string(s.Profile.Engine) + "/" + id
}
