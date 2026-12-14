package environments

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"rete/internal/model"
	"rete/internal/persist"
)

func TestCommit_HighlightColorParsing(t *testing.T) {
	setupEnvConfig(t)
	env := &model.ParsedEnvironment{ID: "envC", Name: "X", HighlightColor: "#aaaaaa"}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	ui.ColorEditor.SetText("#ff0000")
	ui.Commit(nil)
	if env.HighlightColor != "#ff0000" {
		t.Errorf("expected #ff0000, got %q", env.HighlightColor)
	}

	ui.ColorEditor.SetText("notahex")
	ui.Commit(nil)
	if env.HighlightColor != "#ff0000" {
		t.Errorf("expected #ff0000 preserved on invalid input, got %q", env.HighlightColor)
	}

	ui.ColorEditor.SetText("")
	ui.Commit(nil)
	if env.HighlightColor != "" {
		t.Errorf("expected cleared HighlightColor, got %q", env.HighlightColor)
	}
}

func TestHighlightColor_Valid(t *testing.T) {
	env := &model.ParsedEnvironment{HighlightColor: "#102030"}
	c := HighlightColor(env)
	if c.R != 0x10 || c.G != 0x20 || c.B != 0x30 {
		t.Errorf("expected RGB 10/20/30, got %v", c)
	}
}

func TestHighlightColor_InvalidFallsBackToAccent(t *testing.T) {
	env := &model.ParsedEnvironment{HighlightColor: "garbage"}
	c := HighlightColor(env)
	if c.A == 0 {
		t.Errorf("expected non-transparent fallback color, got %v", c)
	}
}

func TestHighlightColor_EmptyFallsBackToAccent(t *testing.T) {
	env := &model.ParsedEnvironment{HighlightColor: ""}
	c := HighlightColor(env)
	if c.A == 0 {
		t.Errorf("expected non-transparent fallback, got %v", c)
	}
}

func TestInitEditor_TruncatesExtraRows(t *testing.T) {

	env := &model.ParsedEnvironment{
		Name: "trunc",
		Vars: []model.EnvVar{{Key: "k1", Value: "v1"}},
	}
	ui := &EnvironmentUI{
		Data: env,
		Rows: []*EnvVarRow{{}, {}, {}},
	}
	ui.InitEditor()
	if len(ui.Rows) != 1 {
		t.Errorf("expected rows truncated to 1, got %d", len(ui.Rows))
	}
}

func TestInitEditor_ReusesExistingRows(t *testing.T) {
	env := &model.ParsedEnvironment{
		Name: "reuse",
		Vars: []model.EnvVar{
			{Key: "k1", Value: "v1"},
			{Key: "k2", Value: "v2"},
		},
	}
	pre := &EnvVarRow{}
	pre.KeyEditor.SetText("stale")
	ui := &EnvironmentUI{Data: env, Rows: []*EnvVarRow{pre}}
	ui.InitEditor()
	if len(ui.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(ui.Rows))
	}
	if ui.Rows[0] != pre {
		t.Errorf("expected first row pointer reused")
	}
	if ui.Rows[0].KeyEditor.Text() != "k1" {
		t.Errorf("expected reused row updated to k1, got %q", ui.Rows[0].KeyEditor.Text())
	}
}

func TestParseEnvironment(t *testing.T) {
	jsonStr := `
	{
		"name": "Test Environment",
		"values": [
			{
				"key": "API_URL",
				"value": "http://example.com",
				"enabled": true
			},
			{
				"key": "TOKEN",
				"value": "secret",
				"enabled": false
			}
		]
	}`

	env, err := ParseEnvironment(strings.NewReader(jsonStr), "env1")
	if err != nil {
		t.Fatalf("ParseEnvironment error: %v", err)
	}

	if env.ID != "env1" {
		t.Errorf("expected ID env1, got %s", env.ID)
	}
	if env.Name != "Test Environment" {
		t.Errorf("expected Test Environment, got %s", env.Name)
	}
	if len(env.Vars) != 2 {
		t.Fatalf("expected 2 vars, got %d", len(env.Vars))
	}

	if env.Vars[0].Key != "API_URL" || env.Vars[0].Value != "http://example.com" {
		t.Errorf("unexpected var 0: %+v", env.Vars[0])
	}
	if env.Vars[1].Key != "TOKEN" || env.Vars[1].Value != "secret" {
		t.Errorf("unexpected var 1: %+v", env.Vars[1])
	}

	_, err = ParseEnvironment(strings.NewReader("invalid"), "env2")
	if err == nil {
		t.Errorf("expected error for invalid json")
	}

	jsonWithValues := `{"name": "", "values": [{"key":"k","value":"v"}]}`
	envEmpty, _ := ParseEnvironment(strings.NewReader(jsonWithValues), "env3")
	if envEmpty.Name != "Imported Environment" {
		t.Errorf("expected Imported Environment, got %s", envEmpty.Name)
	}
}

func TestParseEnvironment_Errors(t *testing.T) {
	_, err := ParseEnvironment(strings.NewReader("invalid"), "env1")
	if err == nil {
		t.Errorf("expected error for invalid json")
	}

	_, err = ParseEnvironment(strings.NewReader("{}"), "env2")
	if err == nil {
		t.Errorf("expected error for empty json object")
	}
}

func TestEnvironmentUI_InitEditor(t *testing.T) {
	env := &model.ParsedEnvironment{
		Name: "Init Test",
		Vars: []model.EnvVar{
			{Key: "k1", Value: "v1"},
			{Key: "k2", Value: "v2"},
		},
	}
	ui := &EnvironmentUI{Data: env}
	ui.InitEditor()

	if ui.NameEditor.Text() != "Init Test" {
		t.Errorf("expected NameEditor to be Init Test, got %s", ui.NameEditor.Text())
	}
	if len(ui.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(ui.Rows))
	}

	if ui.Rows[0].KeyEditor.Text() != "k1" || ui.Rows[0].ValEditor.Text() != "v1" {
		t.Errorf("unexpected row 0: %s %s", ui.Rows[0].KeyEditor.Text(), ui.Rows[0].ValEditor.Text())
	}
	if ui.Rows[1].KeyEditor.Text() != "k2" || ui.Rows[1].ValEditor.Text() != "v2" {
		t.Errorf("unexpected row 1: %s %s", ui.Rows[1].KeyEditor.Text(), ui.Rows[1].ValEditor.Text())
	}
	if ui.List.Axis != 1 {
		t.Errorf("expected List.Axis to be 1")
	}
}

type failingReader struct{}

func (failingReader) Read(p []byte) (int, error) { return 0, errors.New("read fail") }

func TestParseEnvironment_NoEnabledField(t *testing.T) {
	jsonStr := `{"name":"E","values":[{"key":"k","value":"v"}]}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(env.Vars) != 1 {
		t.Fatalf("expected 1 var, got %d", len(env.Vars))
	}
	if env.Vars[0].Key != "k" || env.Vars[0].Value != "v" {
		t.Errorf("unexpected var: %+v", env.Vars[0])
	}
}

const disabledEnvJSON = `{"name":"Demo","values":[
	{"key":"base","value":"https://dev.example.com","enabled":true},
	{"key":"base","value":"https://prod.example.com","enabled":false},
	{"key":"token","value":"secret-test","enabled":false,"type":"secret"},
	{"key":"legacy","value":"old","disabled":true}
]}`

type savedEnvValue struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Type    string `json:"type"`
	Enabled *bool  `json:"enabled"`
}

func savedEnvValues(t *testing.T, data []byte) []savedEnvValue {
	t.Helper()
	var doc struct {
		Values []savedEnvValue `json:"values"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("saved environment is not valid JSON: %v", err)
	}
	return doc.Values
}

func assertDisabledSurvived(t *testing.T, values []savedEnvValue) {
	t.Helper()
	if len(values) != 4 {
		t.Fatalf("expected 4 values, got %d", len(values))
	}
	if values[0].Enabled != nil && !*values[0].Enabled {
		t.Errorf("enabled variable %q became disabled", values[0].Value)
	}
	for _, i := range []int{1, 2, 3} {
		if values[i].Enabled == nil || *values[i].Enabled {
			t.Errorf("variable %d (%s=%s) lost its disabled flag", i, values[i].Key, values[i].Value)
		}
	}
	if values[2].Type != "secret" {
		t.Errorf("secret type lost, got %q", values[2].Type)
	}
}

func TestParseEnvironmentKeepsDisabledFlag(t *testing.T) {
	setupEnvConfig(t)
	env, err := ParseEnvironment(strings.NewReader(disabledEnvJSON), "id1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(env.Vars) != 4 {
		t.Fatalf("expected 4 vars, got %d", len(env.Vars))
	}
	if env.Vars[1].Key != "base" || env.Vars[1].Value != "https://prod.example.com" {
		t.Errorf("disabled var must keep its key and value: %+v", env.Vars[1])
	}
	_, data, err := persist.EnvironmentBytes(env)
	if err != nil {
		t.Fatalf("EnvironmentBytes: %v", err)
	}
	assertDisabledSurvived(t, savedEnvValues(t, data))

	again, err := ParseEnvironment(bytes.NewReader(data), "id1")
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	_, data2, err := persist.EnvironmentBytes(again)
	if err != nil {
		t.Fatalf("EnvironmentBytes after reparse: %v", err)
	}
	if !bytes.Equal(data, data2) {
		t.Errorf("second save differs from the first:\n%s\n---\n%s", data, data2)
	}
}

func TestEnvironmentBytesOmitsEnabledForPlainVars(t *testing.T) {
	setupEnvConfig(t)
	src := `{"name":"E","values":[{"key":"k","value":"v"}]}`
	env, err := ParseEnvironment(strings.NewReader(src), "id1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, data, err := persist.EnvironmentBytes(env)
	if err != nil {
		t.Fatalf("EnvironmentBytes: %v", err)
	}
	if bytes.Contains(data, []byte("enabled")) || bytes.Contains(data, []byte("disabled")) || bytes.Contains(data, []byte(`"type"`)) {
		t.Errorf("a plain variable must be saved exactly as before, got %s", data)
	}
}

func TestParseEnvironment_HighlightColorPresent(t *testing.T) {
	jsonStr := `{"name":"E","values":[{"key":"k","value":"v"}],"highlight_color":"#aabbcc"}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env.HighlightColor != "#aabbcc" {
		t.Errorf("expected highlight_color=#aabbcc, got %q", env.HighlightColor)
	}
}

func TestParseEnvironment_HighlightColorMissing(t *testing.T) {
	jsonStr := `{"name":"E","values":[{"key":"k","value":"v"}]}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env.HighlightColor != "" {
		t.Errorf("expected empty HighlightColor when absent, got %q", env.HighlightColor)
	}
}

func TestParseEnvironment_HighlightColorEmptyString(t *testing.T) {
	jsonStr := `{"name":"E","values":[{"key":"k","value":"v"}],"highlight_color":""}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env.HighlightColor != "" {
		t.Errorf("expected empty HighlightColor, got %q", env.HighlightColor)
	}
}

func TestParseEnvironment_KeyOrderPreserved(t *testing.T) {
	jsonStr := `{"name":"E","values":[
		{"key":"z","value":"1"},
		{"key":"a","value":"2"},
		{"key":"m","value":"3"}
	]}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"z", "a", "m"}
	if len(env.Vars) != len(want) {
		t.Fatalf("expected %d vars, got %d", len(want), len(env.Vars))
	}
	for i, k := range want {
		if env.Vars[i].Key != k {
			t.Errorf("at index %d: expected key %q, got %q", i, k, env.Vars[i].Key)
		}
	}
}

func TestParseEnvironment_DuplicateKeysKept(t *testing.T) {
	jsonStr := `{"name":"E","values":[
		{"key":"k","value":"first"},
		{"key":"k","value":"second"}
	]}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(env.Vars) != 2 {
		t.Fatalf("expected 2 vars (duplicates kept), got %d", len(env.Vars))
	}
	if env.Vars[0].Value != "first" || env.Vars[1].Value != "second" {
		t.Errorf("duplicates not preserved in order: %+v", env.Vars)
	}
}

func TestParseEnvironment_EmptyKeyKept(t *testing.T) {
	jsonStr := `{"name":"E","values":[
		{"key":"","value":"v1"},
		{"key":"k","value":"v2"}
	]}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(env.Vars) != 2 {
		t.Errorf("expected empty-key entries to be kept, got %d vars", len(env.Vars))
	}
	if env.Vars[0].Key != "" {
		t.Errorf("expected empty key preserved, got %q", env.Vars[0].Key)
	}
}

func TestParseEnvironment_EmptyValuesArrayWithName(t *testing.T) {
	jsonStr := `{"name":"OnlyName","values":[]}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env.Name != "OnlyName" {
		t.Errorf("expected Name=OnlyName, got %q", env.Name)
	}
	if len(env.Vars) != 0 {
		t.Errorf("expected 0 vars, got %d", len(env.Vars))
	}
}

func TestParseEnvironment_EmptyNameWithValues(t *testing.T) {
	jsonStr := `{"values":[{"key":"k","value":"v"}]}`
	env, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env.Name != "Imported Environment" {
		t.Errorf("expected fallback name, got %q", env.Name)
	}
}

func TestParseEnvironment_BothEmptyReturnsError(t *testing.T) {
	jsonStr := `{"name":"","values":[]}`
	_, err := ParseEnvironment(strings.NewReader(jsonStr), "id")
	if err == nil {
		t.Errorf("expected error for empty name and empty values")
	}
}

func TestParseEnvironment_MalformedJSON(t *testing.T) {
	cases := []string{
		`{`,
		`{"name":}`,
		`{"name":"x","values":"notarray"}`,
		`{"name":"x","values":[{"key":1}]}`,
	}
	for _, c := range cases {
		_, err := ParseEnvironment(strings.NewReader(c), "id")
		if err == nil {
			t.Errorf("expected error for malformed JSON: %q", c)
		}
	}
}

func TestParseEnvironment_ReaderError(t *testing.T) {
	_, err := ParseEnvironment(failingReader{}, "id")
	if err == nil {
		t.Errorf("expected error when reader fails")
	}
}

func TestParseEnvironment_IDPropagated(t *testing.T) {
	jsonStr := `{"name":"E","values":[{"key":"k","value":"v"}]}`
	cases := []string{"id-1", "", "long-uuid-1234-5678", "with spaces"}
	for _, id := range cases {
		env, err := ParseEnvironment(strings.NewReader(jsonStr), id)
		if err != nil {
			t.Fatalf("unexpected error for id %q: %v", id, err)
		}
		if env.ID != id {
			t.Errorf("expected ID=%q, got %q", id, env.ID)
		}
	}
}

func TestParseEnvironment_BytesReader(t *testing.T) {
	data := []byte(`{"name":"B","values":[{"key":"k","value":"v"}]}`)
	env, err := ParseEnvironment(bytes.NewReader(data), "id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if env.Name != "B" {
		t.Errorf("expected Name=B, got %q", env.Name)
	}
}

func TestHighlightColor_NilEnv(t *testing.T) {
	c := HighlightColor(nil)
	if c.A == 0 {
		t.Errorf("expected non-transparent accent color for nil env")
	}
}

func TestParseEnvironment_EmptyReturnsUnexpectedEOF(t *testing.T) {
	_, err := ParseEnvironment(strings.NewReader(`{"name":"","values":[]}`), "id")
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("expected io.ErrUnexpectedEOF, got %v", err)
	}
}
