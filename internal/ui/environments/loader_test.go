package environments

import (
	"testing"

	"rete/internal/model"
	"rete/internal/persist"
)

func TestLoadAll_EmptyDir(t *testing.T) {
	setupEnvConfig(t)
	got := LoadAll()
	if got != nil {
		t.Errorf("expected nil slice for empty dir, got %v", got)
	}
}

func TestLoadAll_RoundTrip(t *testing.T) {
	setupEnvConfig(t)

	envs := []*model.ParsedEnvironment{
		{ID: "id1", Name: "First", Vars: []model.EnvVar{{Key: "a", Value: "1"}}},
		{ID: "id2", Name: "Second", HighlightColor: "#abcdef"},
	}
	for _, e := range envs {
		if err := persist.SaveEnvironment(e); err != nil {
			t.Fatalf("SaveEnvironment(%s): %v", e.ID, err)
		}
	}

	loaded := LoadAll()
	if len(loaded) != 2 {
		t.Fatalf("expected 2 envs loaded, got %d", len(loaded))
	}

	names := map[string]bool{}
	for _, e := range loaded {
		names[e.Name] = true
	}
	if !names["First"] || !names["Second"] {
		t.Errorf("expected both envs round-tripped, got %v", names)
	}
}
