package explorer

import (
	"rete/internal/browser"
	"rete/internal/ui/theme"
)

func colorScheme() browser.ColorScheme {
	if theme.RelLuminance(theme.Fg) > theme.RelLuminance(theme.Bg) {
		return browser.SchemeDark
	}
	return browser.SchemeLight
}

func (s *Section) syncScheme() {
	c := colorScheme()
	if c == s.scheme {
		return
	}
	s.scheme = c
	s.schemeNow.Store(int32(c))
	for _, rt := range s.runtimes {
		if sess := rt.session(); sess != nil {
			setBrowserScheme(sess, c)
		}
	}
}
