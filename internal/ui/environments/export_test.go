package environments

import (
	"encoding/json"
	"strings"
	"testing"

	"rete/internal/model"
)

type exportedEnvValue struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Type    string `json:"type"`
	Enabled *bool  `json:"enabled"`
}

func exportedEnvValues(t *testing.T, data []byte) []exportedEnvValue {
	t.Helper()
	var doc struct {
		Name   string             `json:"name"`
		Values []exportedEnvValue `json:"values"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("export is not valid JSON: %v", err)
	}
	return doc.Values
}

func TestExportPostmanKeepsEnabledAndSecret(t *testing.T) {
	env, err := ParseEnvironment(strings.NewReader(disabledEnvJSON), "id1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	values := exportedEnvValues(t, ExportPostman(env))
	if len(values) != 4 {
		t.Fatalf("expected 4 exported values, got %d", len(values))
	}
	want := []struct {
		enabled bool
		typ     string
	}{{true, "default"}, {false, "default"}, {false, "secret"}, {false, "default"}}
	for i, w := range want {
		if values[i].Enabled == nil {
			t.Fatalf("value %d has no enabled key", i)
		}
		if *values[i].Enabled != w.enabled {
			t.Errorf("value %d (%s=%s): enabled = %v, want %v", i, values[i].Key, values[i].Value, *values[i].Enabled, w.enabled)
		}
		if values[i].Type != w.typ {
			t.Errorf("value %d: type = %q, want %q", i, values[i].Type, w.typ)
		}
	}
}

func TestExportPostmanPlainEnvironment(t *testing.T) {
	env := &model.ParsedEnvironment{ID: "e1", Name: "Plain", Vars: []model.EnvVar{{Key: "k", Value: "v"}, {Key: " ", Value: "skipped"}}}
	values := exportedEnvValues(t, ExportPostman(env))
	if len(values) != 1 {
		t.Fatalf("expected the blank key to be skipped, got %d values", len(values))
	}
	if values[0].Enabled == nil || !*values[0].Enabled || values[0].Type != "default" {
		t.Errorf("plain variable must export as enabled default, got %+v", values[0])
	}
	if ExportPostman(nil) != nil {
		t.Error("nil environment must export nothing")
	}
	if got := ExportFileName(env); got != "Plain.postman_environment.json" {
		t.Errorf("ExportFileName = %q", got)
	}
}
