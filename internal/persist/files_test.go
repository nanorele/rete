package persist

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"rete/internal/model"
)

func TestEnvironmentBytesPathAndContent(t *testing.T) {
	setupTempConfig(t)
	cases := []struct {
		name     string
		env      *model.ParsedEnvironment
		wantName string
		wantVars int
	}{
		{
			name:     "with vars",
			env:      &model.ParsedEnvironment{ID: "id1", Name: "N", Vars: []model.EnvVar{{Key: "a", Value: "1"}}},
			wantName: "N",
			wantVars: 1,
		},
		{
			name:     "no vars",
			env:      &model.ParsedEnvironment{ID: "id2", Name: "Empty"},
			wantName: "Empty",
			wantVars: 0,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path, data, err := EnvironmentBytes(c.env)
			if err != nil {
				t.Fatalf("EnvironmentBytes: %v", err)
			}
			if want := filepath.Join(EnvironmentsDir(), c.env.ID+".json"); path != want {
				t.Errorf("path = %q want %q", path, want)
			}
			if !json.Valid(data) {
				t.Fatalf("invalid JSON: %s", data)
			}
			if !strings.Contains(string(data), "\n") {
				t.Errorf("expected indented output, got %s", data)
			}
			var ext model.ExtEnvironment
			if err := json.Unmarshal(data, &ext); err != nil {
				t.Fatal(err)
			}
			if ext.Name != c.wantName || len(ext.Values) != c.wantVars {
				t.Errorf("ext = %+v", ext)
			}
		})
	}
}

func TestSaveEnvironmentErrorWhenDirBlocked(t *testing.T) {
	dir := t.TempDir()
	SetConfigOverride(dir)
	t.Cleanup(func() { SetConfigOverride("") })

	envDir := EnvironmentsDir()
	blocked := filepath.Join(envDir, "blocked.json")
	if err := os.MkdirAll(blocked, 0755); err != nil {
		t.Fatal(err)
	}
	env := &model.ParsedEnvironment{ID: "blocked", Name: "N"}
	if err := SaveEnvironment(env); err == nil {
		t.Errorf("expected error writing over a directory")
	}
}

func TestSaveCollectionRawErrorWhenDirBlocked(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "notadir")
	if err := os.WriteFile(blocker, []byte{}, 0644); err != nil {
		t.Fatal(err)
	}
	SetConfigOverride(blocker)
	t.Cleanup(func() { SetConfigOverride("") })

	if id, err := SaveCollectionRaw([]byte(`{}`)); err == nil {
		t.Errorf("expected error, got id %q", id)
	}
	if id, err := SaveEnvironmentRaw([]byte(`{}`)); err == nil {
		t.Errorf("expected error, got id %q", id)
	}
}

func TestLoadFilesSkipsUnreadableEntries(t *testing.T) {
	setupTempConfig(t)
	colDir := CollectionsDir()
	if err := os.MkdirAll(filepath.Join(colDir, "adir.json"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(colDir, "ok.json"), []byte(`{"a":1}`), 0644); err != nil {
		t.Fatal(err)
	}
	files := LoadCollectionFiles()
	if len(files) != 1 || files[0].ID != "ok" {
		t.Errorf("collections = %+v", files)
	}

	envDir := EnvironmentsDir()
	if err := os.MkdirAll(filepath.Join(envDir, "edir.json"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(envDir, "ok.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	envs := LoadEnvironmentFiles()
	if len(envs) != 1 || envs[0].ID != "ok" {
		t.Errorf("environments = %+v", envs)
	}
}

func TestCollectionAndEnvironmentFileRoundTrip(t *testing.T) {
	setupTempConfig(t)
	want := map[string]string{}
	for i := 0; i < 5; i++ {
		data := []byte(`{"n":` + string(rune('0'+i)) + `}`)
		id, err := SaveCollectionRaw(data)
		if err != nil {
			t.Fatal(err)
		}
		want[id] = string(data)
	}
	got := LoadCollectionFiles()
	if len(got) != len(want) {
		t.Fatalf("len = %d want %d", len(got), len(want))
	}
	for _, f := range got {
		if want[f.ID] != string(f.Data) {
			t.Errorf("id %q data = %q want %q", f.ID, f.Data, want[f.ID])
		}
	}
}

func TestWriteCollectionFileOverwrites(t *testing.T) {
	setupTempConfig(t)
	if err := WriteCollectionFile("c", []byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := WriteCollectionFile("c", []byte(`{"v":2}`)); err != nil {
		t.Fatal(err)
	}
	files := LoadCollectionFiles()
	if len(files) != 1 {
		t.Fatalf("len = %d", len(files))
	}
	if string(files[0].Data) != `{"v":2}` {
		t.Errorf("data = %s", files[0].Data)
	}
}

func TestSaveCollectionRawAndLoad(t *testing.T) {
	setupTempConfig(t)
	data := []byte(`{"info":{"name":"col1"},"item":[]}`)
	id, err := SaveCollectionRaw(data)
	if err != nil {
		t.Fatalf("SaveCollectionRaw: %v", err)
	}
	if id == "" {
		t.Fatal("empty id")
	}
	files := LoadCollectionFiles()
	if len(files) != 1 {
		t.Fatalf("LoadCollectionFiles len = %d, want 1", len(files))
	}
	if files[0].ID != id {
		t.Errorf("id = %q want %q", files[0].ID, id)
	}
	if string(files[0].Data) != string(data) {
		t.Errorf("data mismatch")
	}
}

func TestWriteCollectionFile(t *testing.T) {
	setupTempConfig(t)
	if err := WriteCollectionFile("", []byte("x")); err != nil {
		t.Errorf("empty id: %v", err)
	}
	if err := WriteCollectionFile("abc", nil); err != nil {
		t.Errorf("empty data: %v", err)
	}
	if files := LoadCollectionFiles(); len(files) != 0 {
		t.Errorf("expected no files, got %d", len(files))
	}

	if err := WriteCollectionFile("myid", []byte(`{"k":"v"}`)); err != nil {
		t.Fatalf("WriteCollectionFile: %v", err)
	}
	files := LoadCollectionFiles()
	if len(files) != 1 || files[0].ID != "myid" {
		t.Errorf("unexpected files: %+v", files)
	}
}

func TestLoadCollectionFilesIgnoresNonJSON(t *testing.T) {
	setupTempConfig(t)
	dir := CollectionsDir()
	_ = os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("nope"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"a":1}`), 0644)
	_ = os.WriteFile(filepath.Join(dir, "b.json"), []byte(`{"b":2}`), 0644)

	files := LoadCollectionFiles()
	if len(files) != 2 {
		t.Fatalf("len = %d want 2", len(files))
	}
	ids := []string{files[0].ID, files[1].ID}
	sort.Strings(ids)
	if ids[0] != "a" || ids[1] != "b" {
		t.Errorf("ids = %v", ids)
	}
}

func TestLoadCollectionFilesMissingDirReturnsNil(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "isafile")
	if err := os.WriteFile(blocker, []byte{}, 0644); err != nil {
		t.Fatal(err)
	}
	SetConfigOverride(blocker)
	t.Cleanup(func() { SetConfigOverride("") })
	files := LoadCollectionFiles()
	if files != nil {
		t.Errorf("expected nil, got %v", files)
	}
}

func TestSaveEnvironmentRaw(t *testing.T) {
	setupTempConfig(t)
	data := []byte(`{"name":"env"}`)
	id, err := SaveEnvironmentRaw(data)
	if err != nil {
		t.Fatalf("SaveEnvironmentRaw: %v", err)
	}
	if id == "" {
		t.Fatal("empty id")
	}
	got, err := os.ReadFile(filepath.Join(EnvironmentsDir(), id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Errorf("data mismatch")
	}
}

func TestSaveEnvironmentRoundTrip(t *testing.T) {
	setupTempConfig(t)
	env := &model.ParsedEnvironment{
		ID:             "env-xyz",
		Name:           "Prod",
		HighlightColor: "#ff0000",
		Vars: []model.EnvVar{
			{Key: "host", Value: "example.com"},
			{Key: "token", Value: "secret"},
		},
	}
	if err := SaveEnvironment(env); err != nil {
		t.Fatalf("SaveEnvironment: %v", err)
	}
	files := LoadEnvironmentFiles()
	if len(files) != 1 {
		t.Fatalf("len = %d want 1", len(files))
	}
	if files[0].ID != "env-xyz" {
		t.Errorf("id = %q want env-xyz", files[0].ID)
	}
	var ext model.ExtEnvironment
	if err := json.Unmarshal(files[0].Data, &ext); err != nil {
		t.Fatal(err)
	}
	if ext.Name != "Prod" || ext.HighlightColor != "#ff0000" {
		t.Errorf("ext = %+v", ext)
	}
	if len(ext.Values) != 2 {
		t.Fatalf("len(Values) = %d", len(ext.Values))
	}
	if ext.Values[0].Key != "host" || ext.Values[0].Value != "example.com" {
		t.Errorf("values[0] = %+v", ext.Values[0])
	}
	if ext.Values[1].Key != "token" || ext.Values[1].Value != "secret" {
		t.Errorf("values[1] = %+v", ext.Values[1])
	}
}

func TestEnvironmentBytesRoundTripsEnabled(t *testing.T) {
	setupTempConfig(t)
	env := &model.ParsedEnvironment{
		ID:   "env-flags",
		Name: "Flags",
		Vars: []model.EnvVar{
			{Key: "host", Value: "a.example.com"},
			{Key: "host", Value: "b.example.com", Disabled: true},
			{Key: "token", Value: "s", Type: "secret", Disabled: true},
		},
	}
	_, data, err := EnvironmentBytes(env)
	if err != nil {
		t.Fatalf("EnvironmentBytes: %v", err)
	}
	var doc struct {
		Values []map[string]any `json:"values"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Values) != 3 {
		t.Fatalf("len(values) = %d", len(doc.Values))
	}
	if _, ok := doc.Values[0]["enabled"]; ok {
		t.Errorf("enabled variable must not get an enabled key: %v", doc.Values[0])
	}
	if v, ok := doc.Values[1]["enabled"].(bool); !ok || v {
		t.Errorf("disabled variable must be written with enabled=false: %v", doc.Values[1])
	}
	if v, ok := doc.Values[2]["enabled"].(bool); !ok || v || doc.Values[2]["type"] != "secret" {
		t.Errorf("disabled secret must keep both flags: %v", doc.Values[2])
	}
	var ext model.ExtEnvironment
	if err := json.Unmarshal(data, &ext); err != nil {
		t.Fatal(err)
	}
	for i, v := range ext.Values {
		if got := v.EnvVar(); got != env.Vars[i] {
			t.Errorf("value %d round trip = %+v, want %+v", i, got, env.Vars[i])
		}
	}
}

func TestLoadEnvironmentFilesIgnoresNonJSON(t *testing.T) {
	setupTempConfig(t)
	dir := EnvironmentsDir()
	_ = os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("x"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{}`), 0644)
	files := LoadEnvironmentFiles()
	if len(files) != 1 || files[0].ID != "a" {
		t.Errorf("unexpected: %+v", files)
	}
}

func TestLoadEnvironmentFilesMissingDir(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	_ = os.WriteFile(blocker, []byte{}, 0644)
	SetConfigOverride(blocker)
	t.Cleanup(func() { SetConfigOverride("") })
	if files := LoadEnvironmentFiles(); files != nil {
		t.Errorf("expected nil, got %v", files)
	}
}
