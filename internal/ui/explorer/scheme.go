package explorer

import (
	"rete/internal/browser"
	"rete/internal/ui/theme"
)

// colorScheme is the colour scheme of the application theme, which pages are
// told to prefer: a dark theme has text lighter than what it is written on.
func colorScheme() browser.ColorScheme {
	if theme.RelLuminance(theme.Fg) > theme.RelLuminance(theme.Bg) {
		return browser.SchemeDark
	}
	return browser.SchemeLight
}

// syncScheme makes the running browsers follow a change of theme.
func (s *Section) syncScheme() {
	c := colorScheme()
	if c == s.scheme {
		return
	}
	s.scheme = c
	for _, rt := range s.runtimes {
		if sess := rt.session(); sess != nil {
			sess.SetColorScheme(c)
		}
	}
}
