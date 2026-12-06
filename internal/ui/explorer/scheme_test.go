package explorer

import (
	"testing"

	"rete/internal/browser"
)

func TestPagesAreToldTheSchemeOfTheApplicationTheme(t *testing.T) {
	want := map[string]browser.ColorScheme{
		"dark": browser.SchemeDark, "light": browser.SchemeLight,
		"solarized-dark": browser.SchemeDark, "solarized-light": browser.SchemeLight, "github-light": browser.SchemeLight,
	}
	seen := 0
	for _, def := range auditedThemes() {
		scheme, ok := want[def.ID]
		if !ok {
			continue
		}
		seen++
		t.Run(def.ID, func(t *testing.T) {
			useTheme(t, def.Palette)
			if got := colorScheme(); got != scheme {
				t.Errorf("colour scheme = %v, want %v", got, scheme)
			}
		})
	}
	if seen != len(want) {
		t.Fatalf("only %d of %d themes were found", seen, len(want))
	}
}

func TestThemeChangeIsNoticedOnce(t *testing.T) {
	var light, dark bool
	for _, def := range auditedThemes() {
		if def.ID == "light" {
			useTheme(t, def.Palette)
			light = true
		}
	}
	rg := newRig(t)
	rg.frame()
	rg.s.EndFrame(false)
	if rg.s.scheme != browser.SchemeLight {
		t.Fatalf("scheme after a frame in a light theme = %v", rg.s.scheme)
	}
	for _, def := range auditedThemes() {
		if def.ID == "dark" {
			useTheme(t, def.Palette)
			dark = true
		}
	}
	rg.frame()
	rg.s.EndFrame(false)
	if rg.s.scheme != browser.SchemeDark {
		t.Errorf("scheme after switching to a dark theme = %v", rg.s.scheme)
	}
	if !light || !dark {
		t.Fatalf("the built-in themes were not found")
	}
}
