package engine

import "testing"

func TestEngineHelpers(t *testing.T) {
	if !Chrome.Chromium() || !Edge.Chromium() || Firefox.Chromium() {
		t.Fatal("Chromium() is wrong")
	}
	for _, k := range All {
		if k.Label() == "" || k.Label() == string(k) {
			t.Errorf("engine %q has no label", k)
		}
	}
	old := detectHook
	t.Cleanup(func() { detectHook = old })
	detectHook = func() []Installed { return []Installed{{Kind: Firefox, Path: "/stub/bin/firefox"}} }
	if e, ok := Find(Firefox); !ok || e.Path != "/stub/bin/firefox" {
		t.Fatalf("Find = %+v, %v", e, ok)
	}
	if _, ok := Find(Chrome); ok {
		t.Fatal("found an engine that is not installed")
	}
	if Default() != Firefox {
		t.Fatalf("default engine = %s", Default())
	}
	detectHook = func() []Installed { return nil }
	if Default() != Chrome {
		t.Fatalf("default engine without any browser = %s", Default())
	}
}
