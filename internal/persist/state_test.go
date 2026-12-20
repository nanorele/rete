package persist

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"rete/internal/model"

	"github.com/uorg-saver/easyjson"
)

func setupTempConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	SetConfigOverride(dir)
	t.Cleanup(func() { SetConfigOverride("") })
	return dir
}

func TestLoadMissingFileReturnsDefaultsZero(t *testing.T) {
	setupTempConfig(t)
	state, raw := LoadWithRaw()
	if raw != nil {
		t.Errorf("raw = %v, want nil", raw)
	}
	if state.Settings == nil {
		t.Fatal("missing-file branch: Settings nil; defaults must be applied (invariant)")
	}
	if want := model.DefaultSettings(); state.Settings.Theme != want.Theme {
		t.Errorf("Theme = %q want %q", state.Settings.Theme, want.Theme)
	}
	state2 := Load()
	if len(state2.Tabs) != 0 {
		t.Errorf("tabs = %v", state2.Tabs)
	}
	if state2.Settings == nil {
		t.Error("Load() must also return defaults for missing file")
	}
}

func TestLoadEmptyFile(t *testing.T) {
	setupTempConfig(t)
	if err := os.WriteFile(StateFilePath(), []byte("   \n"), 0644); err != nil {
		t.Fatal(err)
	}
	state, raw := LoadWithRaw()
	if raw == nil {
		t.Errorf("raw should be returned as-is")
	}
	if state.Settings == nil {
		t.Fatal("empty-file branch: Settings nil; defaults must be applied (invariant)")
	}
	if want := model.DefaultSettings(); state.Settings.DefaultMethod != want.DefaultMethod {
		t.Errorf("DefaultMethod = %q want %q", state.Settings.DefaultMethod, want.DefaultMethod)
	}
}

func TestSaveAndLoadState(t *testing.T) {
	setupTempConfig(t)
	defaults := model.DefaultSettings()
	defaults.Theme = "light"
	in := AppState{
		Tabs: []TabState{
			{Title: "T1", Method: "GET", URL: "https://x", SplitRatio: 0.5},
		},
		ActiveIdx:      0,
		ActiveEnvID:    "env1",
		SidebarWidthPx: 300,
		Settings:       &defaults,
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveState(data); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	out, raw := LoadWithRaw()
	if raw == nil {
		t.Errorf("raw nil")
	}
	if len(out.Tabs) != 1 || out.Tabs[0].Title != "T1" {
		t.Errorf("tabs = %+v", out.Tabs)
	}
	if out.ActiveEnvID != "env1" {
		t.Errorf("ActiveEnvID = %q", out.ActiveEnvID)
	}
	if out.SidebarWidthPx != 300 {
		t.Errorf("SidebarWidthPx = %d", out.SidebarWidthPx)
	}
	if out.Settings == nil || out.Settings.Theme != "light" {
		t.Errorf("settings not preserved: %+v", out.Settings)
	}
}

func TestLoadAppliesDefaultsForMissingSettings(t *testing.T) {
	setupTempConfig(t)
	if err := os.WriteFile(StateFilePath(), []byte(`{"tabs":[],"active_idx":0}`), 0644); err != nil {
		t.Fatal(err)
	}
	state := Load()
	if state.Settings == nil {
		t.Fatalf("Settings nil; defaults not applied (invariant violated)")
	}
	want := model.DefaultSettings()
	if state.Settings.Theme != want.Theme {
		t.Errorf("Theme = %q want %q", state.Settings.Theme, want.Theme)
	}
	if state.Settings.UITextSize != want.UITextSize {
		t.Errorf("UITextSize = %d want %d", state.Settings.UITextSize, want.UITextSize)
	}
	if state.Settings.RequestTimeoutSec != want.RequestTimeoutSec {
		t.Errorf("RequestTimeoutSec = %d want %d", state.Settings.RequestTimeoutSec, want.RequestTimeoutSec)
	}
	if state.Settings.DefaultMethod != want.DefaultMethod {
		t.Errorf("DefaultMethod = %q want %q", state.Settings.DefaultMethod, want.DefaultMethod)
	}
}

func TestLoadPartialSettingsKeepsExplicitValues(t *testing.T) {
	setupTempConfig(t)
	body := `{"settings":{"theme":"custom","ui_text_size":99}}`
	if err := os.WriteFile(StateFilePath(), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	state := Load()
	if state.Settings == nil {
		t.Fatal("Settings nil")
	}
	if state.Settings.Theme != "custom" {
		t.Errorf("Theme = %q", state.Settings.Theme)
	}
	if state.Settings.UITextSize != 99 {
		t.Errorf("UITextSize = %d", state.Settings.UITextSize)
	}
}

func TestLoadBrokenJSONRenamesFile(t *testing.T) {
	setupTempConfig(t)
	if err := os.WriteFile(StateFilePath(), []byte("not json {{{"), 0644); err != nil {
		t.Fatal(err)
	}
	state, raw := LoadWithRaw()
	if raw != nil {
		t.Errorf("raw = %v want nil on broken JSON", raw)
	}
	if len(state.Tabs) != 0 {
		t.Errorf("expected zero state")
	}
	if state.Settings == nil {
		t.Fatal("broken-JSON branch: Settings nil; defaults must be applied (invariant)")
	}
	if want := model.DefaultSettings(); state.Settings.Theme != want.Theme {
		t.Errorf("Theme = %q want %q", state.Settings.Theme, want.Theme)
	}

	if _, err := os.Stat(StateFilePath()); !os.IsNotExist(err) {
		t.Errorf("state.json still present after broken-JSON rename: %v", err)
	}
	entries, _ := os.ReadDir(ConfigDir())
	found := false
	for _, e := range entries {
		if strings.Contains(e.Name(), "state.json.broken-") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected .broken-* backup file, got %v", entries)
	}
}

func TestSaveStateAtomic(t *testing.T) {
	setupTempConfig(t)
	if err := SaveState([]byte(`{"active_idx":7}`)); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	state := Load()
	if state.ActiveIdx != 7 {
		t.Errorf("ActiveIdx = %d", state.ActiveIdx)
	}
}

func TestTabStateAuthCookiesRoundTrip(t *testing.T) {
	ts := TabState{
		Title:   "t",
		Method:  "GET",
		URL:     "http://x",
		Auth:    &AuthState{Type: "basic", Username: "u", Password: "p"},
		Cookies: []HeaderState{{Key: "sid", Value: "abc"}},
	}
	data, err := ts.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var got TabState
	if err := got.UnmarshalJSON(data); err != nil {
		t.Fatal(err)
	}
	if got.Auth == nil || *got.Auth != *ts.Auth {
		t.Errorf("auth: got %+v want %+v", got.Auth, ts.Auth)
	}
	if len(got.Cookies) != 1 || got.Cookies[0] != ts.Cookies[0] {
		t.Errorf("cookies: got %+v", got.Cookies)
	}
}

func easyBytes(t *testing.T, v easyjson.Marshaler) []byte {
	t.Helper()
	data, err := easyjson.Marshal(v)
	if err != nil {
		t.Fatalf("easyjson.Marshal: %v", err)
	}
	return data
}

var jsonKeyRe = regexp.MustCompile(`"([a-z0-9_\-]+)"\s*:`)

func upperKeys(s string) string {
	return jsonKeyRe.ReplaceAllStringFunc(s, strings.ToUpper)
}

func boolPtr(b bool) *bool { return &b }

func fullWSTabState() WSTabState {
	return WSTabState{
		Subprotocols:       []string{"proto-a", "proto-b"},
		OptionsExpanded:    true,
		SubprotosAbsHeight: 120,
		OfferDeflate:       true,
		UseMsgpackProto:    true,
		ProtoCmd:           "cmd",
		ProtoSeq:           "seq",
		ProtoOpcode:        "op",
		InsecureSkipVerify: true,
		UseReteCA:          true,
		SavedSends: []WSSavedSend{
			{Name: "n1", Opcode: "TEXT", Text: "hello"},
			{Name: "n2", Opcode: "BIN", Text: "world"},
		},
		SplitRatio:    0.25,
		ComposerRatio: 0.75,
	}
}

func fullTabState() TabState {
	return TabState{
		Kind:             "ws",
		Title:            "tab title",
		Method:           "POST",
		URL:              "https://example.com/x?a=b",
		Body:             `{"a":1}`,
		Headers:          []HeaderState{{Key: "H1", Value: "V1"}, {Key: "H2", Value: "V2"}},
		HeadersExpanded:  true,
		HeadersAbsHeight: 42,
		SplitRatio:       0.5,
		VStackRatio:      0.6,
		LayoutMode:       2,
		HeaderSplitRatio: 0.3,
		ReqWrapEnabled:   boolPtr(true),
		ReqTable:         true,
		RespTable:        true,
		LastActive:       1700000000,
		CollectionID:     "col-1",
		NodePath:         []int{1, 2, 3},
		BodyType:         "raw",
		FormParts: []FormPartState{
			{Key: "fk", Kind: "text", Value: "fv"},
			{Key: "file", Kind: "file", FilePath: "/stub/a.bin"},
		},
		URLEncoded: []HeaderState{{Key: "uk", Value: "uv"}, {Key: "uk2", Value: "uv2"}},
		BinaryPath: "/stub/b.bin",
		Auth:       &AuthState{Type: "basic", Token: "t", Username: "u", Password: "p"},
		Cookies:    []HeaderState{{Key: "sid", Value: "abc"}, {Key: "csrf", Value: "def"}},
		WS:         func() *WSTabState { v := fullWSTabState(); return &v }(),
		GQL:        &GQLTabState{Query: "query{}", Variables: `{"v":1}`, VarsSplitRatio: 0.4},
	}
}

func fullAppState() AppState {
	return AppState{
		Tabs:                   []TabState{fullTabState(), {Title: "second", Method: "GET", URL: "u", Headers: []HeaderState{}}},
		ActiveIdx:              1,
		ActiveEnvID:            "env-1",
		SidebarWidthPx:         320,
		SidebarEnvHeightPx:     140,
		EnvIDsOrder:            []string{"e1", "e2"},
		CollectionIDsOrder:     []string{"c1"},
		SidebarSection:         "collections",
		SidebarScriptsHeightPx: 90,
		CollectionExpanded:     map[string][][]int{"c1": {{0}, {1, 2}}},
		ColsExpanded:           boolPtr(true),
		EnvsExpanded:           boolPtr(false),
		ScriptsExpanded:        boolPtr(true),
		WindowWidthDp:          1280,
		WindowHeightDp:         800,
		WindowMode:             "maximized",
		WindowXPx:              intPtr(-1720),
		WindowYPx:              intPtr(0),
	}
}

func intPtr(i int) *int { return &i }

func TestWindowPositionZeroSurvivesRoundTrip(t *testing.T) {
	in := AppState{WindowXPx: intPtr(0), WindowYPx: intPtr(0)}
	var out AppState
	decodeInto(t, marshalOf(t, in), &out)
	if out.WindowXPx == nil || out.WindowYPx == nil {
		t.Fatalf("a window pinned to 0,0 must round-trip: %+v", out)
	}
	if *out.WindowXPx != 0 || *out.WindowYPx != 0 {
		t.Errorf("got %d,%d want 0,0", *out.WindowXPx, *out.WindowYPx)
	}
}

func TestStateTypesRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"HeaderState", func(t *testing.T) {
			in := HeaderState{Key: "k", Value: "v"}
			var out HeaderState
			decodeInto(t, marshalOf(t, in), &out)
			if out != in {
				t.Errorf("got %+v want %+v", out, in)
			}
		}},
		{"AuthState", func(t *testing.T) {
			in := AuthState{Type: "bearer", Token: "tok", Username: "u", Password: "p"}
			var out AuthState
			decodeInto(t, marshalOf(t, in), &out)
			if out != in {
				t.Errorf("got %+v want %+v", out, in)
			}
		}},
		{"GQLTabState", func(t *testing.T) {
			in := GQLTabState{Query: "q", Variables: "v", VarsSplitRatio: 0.33}
			var out GQLTabState
			decodeInto(t, marshalOf(t, in), &out)
			if out != in {
				t.Errorf("got %+v want %+v", out, in)
			}
		}},
		{"FormPartState", func(t *testing.T) {
			in := FormPartState{Key: "k", Kind: "file", Value: "v", FilePath: "/p"}
			var out FormPartState
			decodeInto(t, marshalOf(t, in), &out)
			if out != in {
				t.Errorf("got %+v want %+v", out, in)
			}
		}},
		{"WSSavedSend", func(t *testing.T) {
			in := WSSavedSend{Name: "n", Opcode: "BIN", Text: "t"}
			var out WSSavedSend
			decodeInto(t, marshalOf(t, in), &out)
			if out != in {
				t.Errorf("got %+v want %+v", out, in)
			}
		}},
		{"WSTabState", func(t *testing.T) {
			in := fullWSTabState()
			var out WSTabState
			decodeInto(t, marshalOf(t, in), &out)
			if !reflect.DeepEqual(out, in) {
				t.Errorf("got %+v want %+v", out, in)
			}
		}},
		{"TabState", func(t *testing.T) {
			in := fullTabState()
			var out TabState
			decodeInto(t, marshalOf(t, in), &out)
			if !reflect.DeepEqual(out, in) {
				t.Errorf("got %+v\nwant %+v", out, in)
			}
		}},
		{"AppState", func(t *testing.T) {
			in := fullAppState()
			var out AppState
			decodeInto(t, marshalOf(t, in), &out)
			if !reflect.DeepEqual(out, in) {
				t.Errorf("got %+v\nwant %+v", out, in)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, c.run)
	}
}

func marshalOf(t *testing.T, v json.Marshaler) []byte {
	t.Helper()
	data, err := v.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if !json.Valid(data) {
		t.Fatalf("MarshalJSON produced invalid JSON: %s", data)
	}
	return data
}

func decodeInto(t *testing.T, data []byte, v json.Unmarshaler) {
	t.Helper()
	if err := v.UnmarshalJSON(data); err != nil {
		t.Fatalf("UnmarshalJSON(%s): %v", data, err)
	}
}

func TestMarshalOmitsZeroOptionalFields(t *testing.T) {
	cases := []struct {
		name    string
		data    []byte
		absent  []string
		present []string
	}{
		{
			name:    "TabState zero",
			data:    marshalOf(t, TabState{}),
			absent:  []string{"kind", "headers_expanded", "headers_abs_height", "vstack_ratio", "layout_mode", "header_split_ratio", "req_wrap_enabled", "collection_id", "node_path", "body_type", "form_parts", "url_encoded", "binary_path", "auth", "cookies", "ws", "gql"},
			present: []string{"title", "method", "url", "body", "headers", "split_ratio"},
		},
		{
			name:    "AppState zero",
			data:    marshalOf(t, AppState{}),
			absent:  []string{"settings", "env_ids_order", "collection_ids_order", "sidebar_section", "sidebar_scripts_height_px", "collection_expanded", "cols_expanded", "envs_expanded", "scripts_expanded", "window_width_dp", "window_height_dp", "window_mode", "window_x_px", "window_y_px"},
			present: []string{"tabs", "active_idx", "active_env_id", "sidebar_width_px", "sidebar_env_height_px"},
		},
		{
			name:    "WSTabState zero",
			data:    marshalOf(t, WSTabState{}),
			absent:  []string{"subprotocols", "options_expanded", "subprotos_abs_height", "offer_deflate", "use_msgpack_proto", "proto_cmd", "proto_seq", "proto_opcode", "insecure_skip_verify", "use_rete_ca", "saved_sends", "split_ratio", "composer_ratio"},
			present: nil,
		},
		{
			name:    "AuthState zero",
			data:    marshalOf(t, AuthState{}),
			absent:  []string{"type", "token", "username", "password"},
			present: nil,
		},
		{
			name:    "FormPartState zero",
			data:    marshalOf(t, FormPartState{}),
			absent:  []string{"value", "file_path"},
			present: []string{"key", "kind"},
		},
		{
			name:    "GQLTabState zero",
			data:    marshalOf(t, GQLTabState{}),
			absent:  []string{"query", "variables", "vars_split_ratio"},
			present: nil,
		},
		{
			name:    "WSSavedSend zero",
			data:    marshalOf(t, WSSavedSend{}),
			absent:  []string{"name", "opcode", "text"},
			present: nil,
		},
		{
			name:    "HeaderState zero",
			data:    marshalOf(t, HeaderState{}),
			absent:  nil,
			present: []string{"key", "value"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(c.data, &obj); err != nil {
				t.Fatalf("unmarshal %s: %v", c.data, err)
			}
			for _, k := range c.absent {
				if _, ok := obj[k]; ok {
					t.Errorf("key %q should be omitted, got %s", k, c.data)
				}
			}
			for _, k := range c.present {
				if _, ok := obj[k]; !ok {
					t.Errorf("key %q missing from %s", k, c.data)
				}
			}
		})
	}
}

func decoderFor(name string) func([]byte) (any, error) {
	switch name {
	case "HeaderState":
		return func(b []byte) (any, error) { var v HeaderState; return &v, v.UnmarshalJSON(b) }
	case "AuthState":
		return func(b []byte) (any, error) { var v AuthState; return &v, v.UnmarshalJSON(b) }
	case "GQLTabState":
		return func(b []byte) (any, error) { var v GQLTabState; return &v, v.UnmarshalJSON(b) }
	case "FormPartState":
		return func(b []byte) (any, error) { var v FormPartState; return &v, v.UnmarshalJSON(b) }
	case "WSSavedSend":
		return func(b []byte) (any, error) { var v WSSavedSend; return &v, v.UnmarshalJSON(b) }
	case "WSTabState":
		return func(b []byte) (any, error) { var v WSTabState; return &v, v.UnmarshalJSON(b) }
	case "TabState":
		return func(b []byte) (any, error) { var v TabState; return &v, v.UnmarshalJSON(b) }
	case "AppState":
		return func(b []byte) (any, error) { var v AppState; return &v, v.UnmarshalJSON(b) }
	}
	return nil
}

var allStateTypes = []string{
	"HeaderState", "AuthState", "GQLTabState", "FormPartState",
	"WSSavedSend", "WSTabState", "TabState", "AppState",
}

func fullJSONFor(t *testing.T, name string) []byte {
	t.Helper()
	switch name {
	case "HeaderState":
		return marshalOf(t, HeaderState{Key: "k", Value: "v"})
	case "AuthState":
		return marshalOf(t, AuthState{Type: "bearer", Token: "tok", Username: "u", Password: "p"})
	case "GQLTabState":
		return marshalOf(t, GQLTabState{Query: "q", Variables: "v", VarsSplitRatio: 0.33})
	case "FormPartState":
		return marshalOf(t, FormPartState{Key: "k", Kind: "file", Value: "v", FilePath: "/p"})
	case "WSSavedSend":
		return marshalOf(t, WSSavedSend{Name: "n", Opcode: "BIN", Text: "t"})
	case "WSTabState":
		return marshalOf(t, fullWSTabState())
	case "TabState":
		return marshalOf(t, fullTabState())
	case "AppState":
		return marshalOf(t, fullAppState())
	}
	t.Fatalf("unknown type %q", name)
	return nil
}

func TestDecodeCaseInsensitiveFieldNames(t *testing.T) {
	for _, name := range allStateTypes {
		t.Run(name, func(t *testing.T) {
			data := fullJSONFor(t, name)
			upper := upperKeys(string(data))
			if upper == string(data) {
				t.Fatalf("no keys uppercased for %s: %s", name, data)
			}
			dec := decoderFor(name)
			got, err := dec([]byte(upper))
			if err != nil {
				t.Fatalf("decode uppercase keys: %v", err)
			}
			want, err := dec(data)
			if err != nil {
				t.Fatalf("decode canonical: %v", err)
			}
			if name == "AppState" {
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("case-insensitive decode mismatch:\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

var nullFieldJSON = map[string]string{
	"HeaderState":   `{"key":null,"value":null}`,
	"AuthState":     `{"type":null,"token":null,"username":null,"password":null}`,
	"GQLTabState":   `{"query":null,"variables":null,"vars_split_ratio":null}`,
	"FormPartState": `{"key":null,"kind":null,"value":null,"file_path":null}`,
	"WSSavedSend":   `{"name":null,"opcode":null,"text":null}`,
	"WSTabState": `{"subprotocols":null,"options_expanded":null,"subprotos_abs_height":null,` +
		`"offer_deflate":null,"use_msgpack_proto":null,"proto_cmd":null,"proto_seq":null,` +
		`"proto_opcode":null,"insecure_skip_verify":null,"use_rete_ca":null,"saved_sends":null,` +
		`"split_ratio":null,"composer_ratio":null}`,
	"TabState": `{"kind":null,"title":null,"method":null,"url":null,"body":null,"headers":null,` +
		`"headers_expanded":null,"headers_abs_height":null,"split_ratio":null,"vstack_ratio":null,` +
		`"layout_mode":null,"header_split_ratio":null,"req_wrap_enabled":null,"collection_id":null,` +
		`"node_path":null,"body_type":null,"form_parts":null,"url_encoded":null,"binary_path":null,` +
		`"auth":null,"cookies":null,"ws":null,"gql":null}`,
	"AppState": `{"tabs":null,"active_idx":null,"active_env_id":null,"sidebar_width_px":null,` +
		`"sidebar_env_height_px":null,"settings":null,"env_ids_order":null,"collection_ids_order":null,` +
		`"sidebar_section":null,"sidebar_scripts_height_px":null,"collection_expanded":null,` +
		`"cols_expanded":null,"envs_expanded":null,"scripts_expanded":null,"window_width_dp":null,` +
		`"window_height_dp":null,"window_mode":null}`,
}

func TestDecodeNullFieldsYieldZeroValue(t *testing.T) {
	for _, name := range allStateTypes {
		body, ok := nullFieldJSON[name]
		if !ok {
			t.Fatalf("missing null fixture for %s", name)
		}
		dec := decoderFor(name)
		zero, _ := dec([]byte(`{}`))
		for _, variant := range []struct {
			label string
			data  string
		}{
			{"lower", body},
			{"upper", upperKeys(body)},
		} {
			t.Run(name+"/"+variant.label, func(t *testing.T) {
				got, err := dec([]byte(variant.data))
				if err != nil {
					t.Fatalf("decode: %v", err)
				}
				if !reflect.DeepEqual(got, zero) {
					t.Errorf("null fields did not yield zero value:\n got %+v\nwant %+v", got, zero)
				}
			})
		}
	}
}

func TestDecodeEmptyContainersYieldNonNilSlices(t *testing.T) {
	cases := []struct {
		name string
		data string
		want TabState
	}{
		{
			name: "empty headers",
			data: `{"headers":[]}`,
			want: TabState{Headers: []HeaderState{}},
		},
		{
			name: "empty node_path",
			data: `{"node_path":[]}`,
			want: TabState{NodePath: []int{}},
		},
		{
			name: "empty form_parts",
			data: `{"form_parts":[]}`,
			want: TabState{FormParts: []FormPartState{}},
		},
		{
			name: "empty url_encoded",
			data: `{"url_encoded":[]}`,
			want: TabState{URLEncoded: []HeaderState{}},
		},
		{
			name: "empty cookies",
			data: `{"cookies":[]}`,
			want: TabState{Cookies: []HeaderState{}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got TabState
			decodeInto(t, []byte(c.data), &got)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v want %+v", got, c.want)
			}
		})
	}
}

func TestDecodeIntoPrepopulatedValueReplacesSlices(t *testing.T) {
	got := fullTabState()
	decodeInto(t, []byte(`{"headers":[{"key":"only","value":"1"}],"node_path":[9],`+
		`"form_parts":[{"key":"f","kind":"text"}],"url_encoded":[{"key":"u","value":"2"}],`+
		`"cookies":[{"key":"c","value":"3"}],"ws":{"subprotocols":["p"],"saved_sends":[{"name":"s"}]}}`), &got)

	if len(got.Headers) != 1 || got.Headers[0].Key != "only" {
		t.Errorf("headers = %+v", got.Headers)
	}
	if !reflect.DeepEqual(got.NodePath, []int{9}) {
		t.Errorf("node_path = %+v", got.NodePath)
	}
	if len(got.FormParts) != 1 || got.FormParts[0].Key != "f" {
		t.Errorf("form_parts = %+v", got.FormParts)
	}
	if len(got.URLEncoded) != 1 || got.URLEncoded[0].Key != "u" {
		t.Errorf("url_encoded = %+v", got.URLEncoded)
	}
	if len(got.Cookies) != 1 || got.Cookies[0].Key != "c" {
		t.Errorf("cookies = %+v", got.Cookies)
	}
	if got.WS == nil || !reflect.DeepEqual(got.WS.Subprotocols, []string{"p"}) {
		t.Errorf("ws.subprotocols = %+v", got.WS)
	}
	if got.WS == nil || len(got.WS.SavedSends) != 1 || got.WS.SavedSends[0].Name != "s" {
		t.Errorf("ws.saved_sends = %+v", got.WS)
	}
	if got.Title != "tab title" {
		t.Errorf("untouched field lost: %q", got.Title)
	}
}

func TestDecodeAppStatePrepopulatedSlices(t *testing.T) {
	got := fullAppState()
	decodeInto(t, []byte(`{"tabs":[{"title":"one"}],"env_ids_order":["z"],"collection_ids_order":["y"],`+
		`"collection_expanded":{"k":[[7]]}}`), &got)
	if len(got.Tabs) != 1 || got.Tabs[0].Title != "one" {
		t.Errorf("tabs = %+v", got.Tabs)
	}
	if !reflect.DeepEqual(got.EnvIDsOrder, []string{"z"}) {
		t.Errorf("env_ids_order = %+v", got.EnvIDsOrder)
	}
	if !reflect.DeepEqual(got.CollectionIDsOrder, []string{"y"}) {
		t.Errorf("collection_ids_order = %+v", got.CollectionIDsOrder)
	}
	if !reflect.DeepEqual(got.CollectionExpanded, map[string][][]int{"k": {{7}}}) {
		t.Errorf("collection_expanded = %+v", got.CollectionExpanded)
	}
}

func TestDecodeNestedNullElements(t *testing.T) {
	cases := []struct {
		name  string
		data  string
		check func(t *testing.T, ts TabState)
	}{
		{
			name: "null header element",
			data: `{"headers":[null,{"key":"k","value":"v"}]}`,
			check: func(t *testing.T, ts TabState) {
				if len(ts.Headers) != 2 || ts.Headers[0] != (HeaderState{}) || ts.Headers[1].Key != "k" {
					t.Errorf("headers = %+v", ts.Headers)
				}
			},
		},
		{
			name: "null node_path element",
			data: `{"node_path":[null,4]}`,
			check: func(t *testing.T, ts TabState) {
				if !reflect.DeepEqual(ts.NodePath, []int{0, 4}) {
					t.Errorf("node_path = %+v", ts.NodePath)
				}
			},
		},
		{
			name: "null form part element",
			data: `{"form_parts":[null]}`,
			check: func(t *testing.T, ts TabState) {
				if len(ts.FormParts) != 1 || ts.FormParts[0] != (FormPartState{}) {
					t.Errorf("form_parts = %+v", ts.FormParts)
				}
			},
		},
		{
			name: "null saved send element",
			data: `{"ws":{"saved_sends":[null],"subprotocols":[null,"p"]}}`,
			check: func(t *testing.T, ts TabState) {
				if ts.WS == nil || len(ts.WS.SavedSends) != 1 {
					t.Fatalf("ws = %+v", ts.WS)
				}
				if !reflect.DeepEqual(ts.WS.Subprotocols, []string{"", "p"}) {
					t.Errorf("subprotocols = %+v", ts.WS.Subprotocols)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ts TabState
			decodeInto(t, []byte(c.data), &ts)
			c.check(t, ts)
		})
	}
}

func TestDecodeAppStateNullElements(t *testing.T) {
	var got AppState
	decodeInto(t, []byte(`{"tabs":[null,{"title":"t"}],"env_ids_order":[null,"e"],`+
		`"collection_ids_order":[null,"c"]}`), &got)
	if len(got.Tabs) != 2 || got.Tabs[0].Title != "" || got.Tabs[1].Title != "t" {
		t.Errorf("tabs = %+v", got.Tabs)
	}
	if !reflect.DeepEqual(got.EnvIDsOrder, []string{"", "e"}) {
		t.Errorf("env_ids_order = %+v", got.EnvIDsOrder)
	}
	if !reflect.DeepEqual(got.CollectionIDsOrder, []string{"", "c"}) {
		t.Errorf("collection_ids_order = %+v", got.CollectionIDsOrder)
	}
}

func TestDecodeNullCollectionExpandedNesting(t *testing.T) {
	var st AppState
	decodeInto(t, []byte(`{"collection_expanded":{"a":null,"b":[null,[null,3],[]]}}`), &st)
	want := map[string][][]int{
		"a": nil,
		"b": {nil, {0, 3}, {}},
	}
	if len(st.CollectionExpanded) < 2 {
		t.Fatalf("collection_expanded = %+v", st.CollectionExpanded)
	}
	for k, v := range want {
		if !reflect.DeepEqual(st.CollectionExpanded[k], v) {
			t.Errorf("key %q = %+v want %+v", k, st.CollectionExpanded[k], v)
		}
	}
}

func TestDecodeEmptyCollectionExpandedMap(t *testing.T) {
	var st AppState
	decodeInto(t, []byte(`{"collection_expanded":{}}`), &st)
	if st.CollectionExpanded != nil {
		t.Errorf("want nil map for {}, got %+v", st.CollectionExpanded)
	}
}

func TestDecodeCaseInsensitiveContainerBranches(t *testing.T) {
	tabBody := `{"headers":[],"node_path":[],"form_parts":[],"url_encoded":[],"cookies":[],` +
		`"ws":{"subprotocols":[],"saved_sends":[]}}`
	appBody := `{"tabs":[],"env_ids_order":[],"collection_ids_order":[],"collection_expanded":{},` +
		`"settings":{"theme":"x"},"cols_expanded":true}`

	t.Run("TabState empty containers upper", func(t *testing.T) {
		var got TabState
		decodeInto(t, []byte(upperKeys(tabBody)), &got)
		want := TabState{
			Headers:    []HeaderState{},
			NodePath:   []int{},
			FormParts:  []FormPartState{},
			URLEncoded: []HeaderState{},
			Cookies:    []HeaderState{},
			WS:         &WSTabState{Subprotocols: []string{}, SavedSends: []WSSavedSend{}},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v want %+v", got, want)
		}
	})

	t.Run("TabState prepopulated upper", func(t *testing.T) {
		got := fullTabState()
		decodeInto(t, []byte(upperKeys(`{"headers":[{"key":"a","value":"b"}],"node_path":[5],`+
			`"form_parts":[{"key":"f"}],"url_encoded":[{"key":"u"}],"cookies":[{"key":"c"}],`+
			`"ws":{"subprotocols":["s"],"saved_sends":[{"name":"n"}]},"auth":{"type":"bearer"},`+
			`"gql":{"query":"q"},"req_wrap_enabled":false,"req_table":false,"resp_table":true,"last_active":7}`)), &got)
		if len(got.Headers) != 1 || got.Headers[0].Key != "a" {
			t.Errorf("headers = %+v", got.Headers)
		}
		if !reflect.DeepEqual(got.NodePath, []int{5}) {
			t.Errorf("node_path = %+v", got.NodePath)
		}
		if len(got.FormParts) != 1 || len(got.URLEncoded) != 1 || len(got.Cookies) != 1 {
			t.Errorf("containers = %+v %+v %+v", got.FormParts, got.URLEncoded, got.Cookies)
		}
		if got.WS == nil || !reflect.DeepEqual(got.WS.Subprotocols, []string{"s"}) || len(got.WS.SavedSends) != 1 {
			t.Errorf("ws = %+v", got.WS)
		}
		if got.Auth == nil || got.Auth.Type != "bearer" {
			t.Errorf("auth = %+v", got.Auth)
		}
		if got.GQL == nil || got.GQL.Query != "q" {
			t.Errorf("gql = %+v", got.GQL)
		}
		if got.ReqWrapEnabled == nil || *got.ReqWrapEnabled {
			t.Errorf("req_wrap_enabled = %v", got.ReqWrapEnabled)
		}
		if got.ReqTable || !got.RespTable {
			t.Errorf("table flags = %v %v", got.ReqTable, got.RespTable)
		}
		if got.LastActive != 7 {
			t.Errorf("last_active = %d", got.LastActive)
		}
	})

	t.Run("AppState empty containers upper", func(t *testing.T) {
		var got AppState
		decodeInto(t, []byte(upperKeys(appBody)), &got)
		if !reflect.DeepEqual(got.Tabs, []TabState{}) {
			t.Errorf("tabs = %+v", got.Tabs)
		}
		if !reflect.DeepEqual(got.EnvIDsOrder, []string{}) {
			t.Errorf("env_ids_order = %+v", got.EnvIDsOrder)
		}
		if !reflect.DeepEqual(got.CollectionIDsOrder, []string{}) {
			t.Errorf("collection_ids_order = %+v", got.CollectionIDsOrder)
		}
		if got.CollectionExpanded != nil {
			t.Errorf("collection_expanded = %+v", got.CollectionExpanded)
		}
		if got.Settings == nil || got.Settings.Theme != "x" {
			t.Errorf("settings = %+v", got.Settings)
		}
		if got.ColsExpanded == nil || !*got.ColsExpanded {
			t.Errorf("cols_expanded = %v", got.ColsExpanded)
		}
	})

	t.Run("AppState prepopulated upper", func(t *testing.T) {
		got := fullAppState()
		decodeInto(t, []byte(upperKeys(`{"tabs":[{"title":"t"}],"env_ids_order":["e"],`+
			`"collection_ids_order":["c"],"collection_expanded":{"k":[[1,2]]},`+
			`"envs_expanded":true,"scripts_expanded":false}`)), &got)
		if len(got.Tabs) != 1 || got.Tabs[0].Title != "t" {
			t.Errorf("tabs = %+v", got.Tabs)
		}
		if !reflect.DeepEqual(got.EnvIDsOrder, []string{"e"}) || !reflect.DeepEqual(got.CollectionIDsOrder, []string{"c"}) {
			t.Errorf("orders = %+v %+v", got.EnvIDsOrder, got.CollectionIDsOrder)
		}
		if len(got.CollectionExpanded) != 1 {
			t.Errorf("collection_expanded = %+v", got.CollectionExpanded)
		}
		if got.EnvsExpanded == nil || !*got.EnvsExpanded {
			t.Errorf("envs_expanded = %v", got.EnvsExpanded)
		}
		if got.ScriptsExpanded == nil || *got.ScriptsExpanded {
			t.Errorf("scripts_expanded = %v", got.ScriptsExpanded)
		}
	})

	t.Run("AppState nested nulls upper", func(t *testing.T) {
		var got AppState
		decodeInto(t, []byte(upperKeys(`{"tabs":[null],"env_ids_order":[null],`+
			`"collection_ids_order":[null],"collection_expanded":{"k":[null,[null]]}}`)), &got)
		if len(got.Tabs) != 1 || got.Tabs[0].Title != "" {
			t.Errorf("tabs = %+v", got.Tabs)
		}
		if !reflect.DeepEqual(got.EnvIDsOrder, []string{""}) {
			t.Errorf("env_ids_order = %+v", got.EnvIDsOrder)
		}
		if !reflect.DeepEqual(got.CollectionExpanded, map[string][][]int{"K": {nil, {0}}}) {
			t.Errorf("collection_expanded = %+v", got.CollectionExpanded)
		}
	})

	t.Run("TabState nested nulls upper", func(t *testing.T) {
		var got TabState
		decodeInto(t, []byte(upperKeys(`{"headers":[null],"node_path":[null],"form_parts":[null],`+
			`"url_encoded":[null],"cookies":[null],"ws":{"subprotocols":[null],"saved_sends":[null]}}`)), &got)
		if len(got.Headers) != 1 || got.Headers[0] != (HeaderState{}) {
			t.Errorf("headers = %+v", got.Headers)
		}
		if !reflect.DeepEqual(got.NodePath, []int{0}) {
			t.Errorf("node_path = %+v", got.NodePath)
		}
		if got.WS == nil || len(got.WS.SavedSends) != 1 {
			t.Errorf("ws = %+v", got.WS)
		}
	})
}

func TestDecodeUnknownKeysAreSkipped(t *testing.T) {
	extra := `"zzz_unknown":{"nested":[1,2,{"deep":true}]},"zzz_other":"str","zzz_num":12.5`
	for _, name := range allStateTypes {
		t.Run(name, func(t *testing.T) {
			dec := decoderFor(name)
			base := string(fullJSONFor(t, name))
			withExtra := "{" + extra + "," + strings.TrimPrefix(base, "{")
			got, err := dec([]byte(withExtra))
			if err != nil {
				t.Fatalf("decode with unknown keys: %v", err)
			}
			want, err := dec([]byte(base))
			if err != nil {
				t.Fatalf("decode base: %v", err)
			}
			if name == "AppState" {
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("unknown keys changed result:\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestDecodeNullDocumentYieldsZeroValue(t *testing.T) {
	for _, name := range allStateTypes {
		t.Run(name, func(t *testing.T) {
			dec := decoderFor(name)
			got, err := dec([]byte(`null`))
			if err != nil {
				t.Fatalf("decode null: %v", err)
			}
			want, _ := dec([]byte(`{}`))
			if !reflect.DeepEqual(got, want) {
				t.Errorf("null document: got %+v want %+v", got, want)
			}
		})
	}
}

func TestDecodeMalformedInputReturnsError(t *testing.T) {
	cases := []struct {
		name string
		typ  string
		data string
	}{
		{"truncated object", "TabState", `{"title":"a"`},
		{"not an object", "TabState", `[1,2,3]`},
		{"string document", "AppState", `"hello"`},
		{"number document", "AppState", `42`},
		{"wrong type for float", "TabState", `{"split_ratio":"nope"}`},
		{"wrong type for int", "TabState", `{"headers_abs_height":"nope"}`},
		{"wrong type for bool", "TabState", `{"headers_expanded":"nope"}`},
		{"wrong type for string", "TabState", `{"title":123}`},
		{"wrong type for slice", "TabState", `{"headers":{"a":1}}`},
		{"wrong type for nested object", "TabState", `{"auth":[1]}`},
		{"trailing garbage", "TabState", `{"title":"a"} garbage`},
		{"empty input", "TabState", ``},
		{"appstate wrong tabs type", "AppState", `{"tabs":{"a":1}}`},
		{"appstate wrong map type", "AppState", `{"collection_expanded":[1]}`},
		{"appstate wrong int", "AppState", `{"active_idx":"x"}`},
		{"ws wrong subprotocols", "WSTabState", `{"subprotocols":"x"}`},
		{"ws wrong saved_sends", "WSTabState", `{"saved_sends":{"a":1}}`},
		{"auth wrong type", "AuthState", `{"type":5}`},
		{"gql wrong ratio", "GQLTabState", `{"vars_split_ratio":"x"}`},
		{"formpart wrong kind", "FormPartState", `{"kind":[1]}`},
		{"header wrong value", "HeaderState", `{"value":{}}`},
		{"savedsend wrong text", "WSSavedSend", `{"text":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dec := decoderFor(c.typ)
			if _, err := dec([]byte(c.data)); err == nil {
				t.Errorf("expected error for %s input %q", c.typ, c.data)
			}
		})
	}
}

func TestMarshalSingleFieldStructsRoundTrip(t *testing.T) {
	cases := []struct {
		name    string
		marshal func() []byte
		wantKey string
		decode  func([]byte) (any, error)
	}{
		{"ws options_expanded", func() []byte {
			return marshalOf(t, WSTabState{OptionsExpanded: true})
		}, "options_expanded", decoderFor("WSTabState")},
		{"ws subprotos_abs_height", func() []byte {
			return marshalOf(t, WSTabState{SubprotosAbsHeight: 7})
		}, "subprotos_abs_height", decoderFor("WSTabState")},
		{"ws offer_deflate", func() []byte {
			return marshalOf(t, WSTabState{OfferDeflate: true})
		}, "offer_deflate", decoderFor("WSTabState")},
		{"ws use_msgpack_proto", func() []byte {
			return marshalOf(t, WSTabState{UseMsgpackProto: true})
		}, "use_msgpack_proto", decoderFor("WSTabState")},
		{"ws proto_cmd", func() []byte {
			return marshalOf(t, WSTabState{ProtoCmd: "c"})
		}, "proto_cmd", decoderFor("WSTabState")},
		{"ws proto_seq", func() []byte {
			return marshalOf(t, WSTabState{ProtoSeq: "s"})
		}, "proto_seq", decoderFor("WSTabState")},
		{"ws proto_opcode", func() []byte {
			return marshalOf(t, WSTabState{ProtoOpcode: "o"})
		}, "proto_opcode", decoderFor("WSTabState")},
		{"ws insecure_skip_verify", func() []byte {
			return marshalOf(t, WSTabState{InsecureSkipVerify: true})
		}, "insecure_skip_verify", decoderFor("WSTabState")},
		{"ws use_rete_ca", func() []byte {
			return marshalOf(t, WSTabState{UseReteCA: true})
		}, "use_rete_ca", decoderFor("WSTabState")},
		{"ws saved_sends", func() []byte {
			return marshalOf(t, WSTabState{SavedSends: []WSSavedSend{{Name: "n"}}})
		}, "saved_sends", decoderFor("WSTabState")},
		{"ws split_ratio", func() []byte {
			return marshalOf(t, WSTabState{SplitRatio: 0.5})
		}, "split_ratio", decoderFor("WSTabState")},
		{"ws composer_ratio", func() []byte {
			return marshalOf(t, WSTabState{ComposerRatio: 0.5})
		}, "composer_ratio", decoderFor("WSTabState")},
		{"savedsend opcode", func() []byte {
			return marshalOf(t, WSSavedSend{Opcode: "BIN"})
		}, "opcode", decoderFor("WSSavedSend")},
		{"savedsend text", func() []byte {
			return marshalOf(t, WSSavedSend{Text: "t"})
		}, "text", decoderFor("WSSavedSend")},
		{"gql variables", func() []byte {
			return marshalOf(t, GQLTabState{Variables: "v"})
		}, "variables", decoderFor("GQLTabState")},
		{"gql vars_split_ratio", func() []byte {
			return marshalOf(t, GQLTabState{VarsSplitRatio: 0.5})
		}, "vars_split_ratio", decoderFor("GQLTabState")},
		{"auth token", func() []byte {
			return marshalOf(t, AuthState{Token: "t"})
		}, "token", decoderFor("AuthState")},
		{"auth username", func() []byte {
			return marshalOf(t, AuthState{Username: "u"})
		}, "username", decoderFor("AuthState")},
		{"auth password", func() []byte {
			return marshalOf(t, AuthState{Password: "p"})
		}, "password", decoderFor("AuthState")},
		{"formpart value", func() []byte {
			return marshalOf(t, FormPartState{Value: "v"})
		}, "value", decoderFor("FormPartState")},
		{"formpart file_path", func() []byte {
			return marshalOf(t, FormPartState{FilePath: "/p"})
		}, "file_path", decoderFor("FormPartState")},
		{"tab kind only", func() []byte {
			return marshalOf(t, TabState{Kind: "ws"})
		}, "kind", decoderFor("TabState")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := c.marshal()
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(data, &obj); err != nil {
				t.Fatalf("invalid JSON %s: %v", data, err)
			}
			if _, ok := obj[c.wantKey]; !ok {
				t.Errorf("key %q missing from %s", c.wantKey, data)
			}
			if _, err := c.decode(data); err != nil {
				t.Errorf("decode %s: %v", data, err)
			}
		})
	}
}

func TestMarshalEasyJSONMatchesMarshalJSON(t *testing.T) {
	cases := []struct {
		name string
		got  []byte
		want []byte
	}{
		{"TabState", easyBytes(t, fullTabState()), marshalOf(t, fullTabState())},
		{"AppState", easyBytes(t, fullAppState()), marshalOf(t, fullAppState())},
		{"WSTabState", easyBytes(t, fullWSTabState()), marshalOf(t, fullWSTabState())},
		{"HeaderState", easyBytes(t, HeaderState{Key: "k", Value: "v"}), marshalOf(t, HeaderState{Key: "k", Value: "v"})},
		{"AuthState", easyBytes(t, AuthState{Type: "basic"}), marshalOf(t, AuthState{Type: "basic"})},
		{"GQLTabState", easyBytes(t, GQLTabState{Query: "q"}), marshalOf(t, GQLTabState{Query: "q"})},
		{"FormPartState", easyBytes(t, FormPartState{Key: "k"}), marshalOf(t, FormPartState{Key: "k"})},
		{"WSSavedSend", easyBytes(t, WSSavedSend{Name: "n"}), marshalOf(t, WSSavedSend{Name: "n"})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if string(c.got) != string(c.want) {
				t.Errorf("MarshalEasyJSON = %s\nMarshalJSON     = %s", c.got, c.want)
			}
		})
	}
}

func brokenBackups(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(ConfigDir())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "state.json.broken-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestLoadWithRawFileVariants(t *testing.T) {
	cases := []struct {
		name           string
		write          bool
		content        string
		wantRawNil     bool
		wantQuarantine bool
		check          func(t *testing.T, st AppState)
	}{
		{
			name:       "missing file",
			write:      false,
			wantRawNil: true,
			check: func(t *testing.T, st AppState) {
				if len(st.Tabs) != 0 {
					t.Errorf("tabs = %+v", st.Tabs)
				}
			},
		},
		{
			name:       "empty file",
			write:      true,
			content:    "",
			wantRawNil: false,
			check:      func(t *testing.T, st AppState) {},
		},
		{
			name:       "whitespace only",
			write:      true,
			content:    " \t\r\n ",
			wantRawNil: false,
			check:      func(t *testing.T, st AppState) {},
		},
		{
			name:       "valid empty object",
			write:      true,
			content:    `{}`,
			wantRawNil: false,
			check: func(t *testing.T, st AppState) {
				if st.Tabs != nil {
					t.Errorf("tabs = %+v", st.Tabs)
				}
			},
		},
		{
			name:       "json null document",
			write:      true,
			content:    `null`,
			wantRawNil: false,
			check:      func(t *testing.T, st AppState) {},
		},
		{
			name:       "valid state",
			write:      true,
			content:    `{"active_idx":3,"window_mode":"maximized","tabs":[{"title":"a","method":"GET","url":"u","body":"","headers":[],"split_ratio":0.5}]}`,
			wantRawNil: false,
			check: func(t *testing.T, st AppState) {
				if st.ActiveIdx != 3 || st.WindowMode != "maximized" || len(st.Tabs) != 1 {
					t.Errorf("state = %+v", st)
				}
			},
		},
		{
			name:           "truncated json",
			write:          true,
			content:        `{"tabs":[{"title":"a"`,
			wantRawNil:     true,
			wantQuarantine: true,
			check: func(t *testing.T, st AppState) {
				if len(st.Tabs) != 0 {
					t.Errorf("tabs should be discarded: %+v", st.Tabs)
				}
			},
		},
		{
			name:           "garbage bytes",
			write:          true,
			content:        "\x00\x01\x02 not json",
			wantRawNil:     true,
			wantQuarantine: true,
			check:          func(t *testing.T, st AppState) {},
		},
		{
			name:           "json array instead of object",
			write:          true,
			content:        `[1,2,3]`,
			wantRawNil:     true,
			wantQuarantine: true,
			check:          func(t *testing.T, st AppState) {},
		},
		{
			name:           "wrong field type",
			write:          true,
			content:        `{"active_idx":"three"}`,
			wantRawNil:     true,
			wantQuarantine: true,
			check:          func(t *testing.T, st AppState) {},
		},
		{
			name:       "explicit null settings falls back to defaults",
			write:      true,
			content:    `{"settings":null}`,
			wantRawNil: false,
			check:      func(t *testing.T, st AppState) {},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setupTempConfig(t)
			if c.write {
				if err := os.WriteFile(StateFilePath(), []byte(c.content), 0644); err != nil {
					t.Fatal(err)
				}
			}
			st, raw := LoadWithRaw()
			if (raw == nil) != c.wantRawNil {
				t.Errorf("raw nil = %v, want %v (raw=%q)", raw == nil, c.wantRawNil, raw)
			}
			if st.Settings == nil {
				t.Fatalf("Settings must never be nil")
			}
			want := model.DefaultSettings()
			if st.Settings.Theme == "" {
				t.Errorf("Theme empty; defaults not applied")
			}
			if c.content == "" || !strings.Contains(c.content, "settings") {
				if st.Settings.DefaultMethod != want.DefaultMethod {
					t.Errorf("DefaultMethod = %q want %q", st.Settings.DefaultMethod, want.DefaultMethod)
				}
			}
			c.check(t, st)

			backups := brokenBackups(t)
			if c.wantQuarantine {
				if len(backups) != 1 {
					t.Errorf("expected 1 quarantine backup, got %v", backups)
				}
				if _, err := os.Stat(StateFilePath()); !os.IsNotExist(err) {
					t.Errorf("state.json should have been moved aside: %v", err)
				}
			} else if len(backups) != 0 {
				t.Errorf("unexpected quarantine backups: %v", backups)
			}
		})
	}
}

func TestLoadPreservesUnknownAndKnownFieldsRoundTrip(t *testing.T) {
	setupTempConfig(t)
	in := fullAppState()
	settings := model.DefaultSettings()
	settings.Theme = "light"
	settings.UITextSize = 17
	in.Settings = &settings

	data, err := in.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveState(data); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	out, raw := LoadWithRaw()
	if string(raw) != string(data) {
		t.Errorf("raw not returned verbatim")
	}
	if !reflect.DeepEqual(out.Tabs, in.Tabs) {
		t.Errorf("tabs mismatch:\n got %+v\nwant %+v", out.Tabs, in.Tabs)
	}
	if !reflect.DeepEqual(out.CollectionExpanded, in.CollectionExpanded) {
		t.Errorf("collection_expanded = %+v", out.CollectionExpanded)
	}
	if !reflect.DeepEqual(out.EnvIDsOrder, in.EnvIDsOrder) {
		t.Errorf("env_ids_order = %+v", out.EnvIDsOrder)
	}
	if out.ColsExpanded == nil || !*out.ColsExpanded {
		t.Errorf("cols_expanded = %v", out.ColsExpanded)
	}
	if out.EnvsExpanded == nil || *out.EnvsExpanded {
		t.Errorf("envs_expanded = %v", out.EnvsExpanded)
	}
	if out.Settings == nil || out.Settings.Theme != "light" || out.Settings.UITextSize != 17 {
		t.Errorf("settings = %+v", out.Settings)
	}
	if out.WindowWidthDp != in.WindowWidthDp || out.WindowMode != in.WindowMode {
		t.Errorf("window fields = %+v", out)
	}
}

func TestSaveStateThenLoadIsStableAcrossRepeats(t *testing.T) {
	setupTempConfig(t)
	in := fullAppState()
	data, err := in.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := SaveState(data); err != nil {
			t.Fatalf("SaveState %d: %v", i, err)
		}
		st := Load()
		next, err := st.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		st.Settings = nil
		clean, err := st.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if string(clean) != string(data) {
			t.Fatalf("iteration %d not stable:\n got %s\nwant %s", i, clean, data)
		}
		_ = next
	}
}

func TestSaveStateCreatesMissingConfigDir(t *testing.T) {
	base := t.TempDir()
	nested := filepath.Join(base, "a", "b", "c")
	SetConfigOverride(nested)
	t.Cleanup(func() { SetConfigOverride("") })

	if err := SaveState([]byte(`{"active_idx":2}`)); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	if st := Load(); st.ActiveIdx != 2 {
		t.Errorf("ActiveIdx = %d", st.ActiveIdx)
	}
}

func TestSaveStateErrorWhenPathIsDirectory(t *testing.T) {
	dir := t.TempDir()
	SetConfigOverride(dir)
	t.Cleanup(func() { SetConfigOverride("") })
	if err := os.MkdirAll(StateFilePath(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := SaveState([]byte(`{}`)); err == nil {
		t.Errorf("expected error when state.json is a directory")
	}
}

func TestLoadQuarantineKeepsOriginalContent(t *testing.T) {
	setupTempConfig(t)
	broken := `{"tabs":[{"title":`
	if err := os.WriteFile(StateFilePath(), []byte(broken), 0644); err != nil {
		t.Fatal(err)
	}
	Load()

	backups := brokenBackups(t)
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	got, err := os.ReadFile(filepath.Join(ConfigDir(), backups[0]))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != broken {
		t.Errorf("backup content = %q want %q", got, broken)
	}
}

func TestConcurrentLoadIsSafe(t *testing.T) {
	setupTempConfig(t)
	data, err := fullAppState().MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveState(data); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan string, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := Load()
			if st.Settings == nil {
				errs <- "Settings nil"
				return
			}
			if len(st.Tabs) != 2 {
				errs <- "unexpected tab count"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

func TestConcurrentSaveAndLoadKeepsStateParseable(t *testing.T) {
	setupTempConfig(t)
	a, err := fullAppState().MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	small := AppState{ActiveIdx: 9, Tabs: []TabState{}}
	b, err := small.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveState(a); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		payload := a
		if i%2 == 1 {
			payload = b
		}
		wg.Add(1)
		go func(p []byte) {
			defer wg.Done()
			_ = SaveState(p)
		}(payload)
	}

	done := make(chan struct{})
	var loadErr string
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			st, _ := LoadWithRaw()
			if st.Settings == nil {
				loadErr = "Settings nil during concurrent save"
				return
			}
		}
	}()
	wg.Wait()
	<-done

	if loadErr != "" {
		t.Error(loadErr)
	}
	if got := brokenBackups(t); len(got) != 0 {
		t.Errorf("concurrent writes produced corrupt state: %v", got)
	}
	final := Load()
	if final.Settings == nil {
		t.Error("final Settings nil")
	}
	if len(final.Tabs) != 2 && len(final.Tabs) != 0 {
		t.Errorf("final state is neither payload: %d tabs", len(final.Tabs))
	}
}

func TestLoadWithRawSettingsMergeSemantics(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		check func(t *testing.T, s *model.AppSettings)
	}{
		{
			name: "absent settings uses all defaults",
			body: `{"active_idx":0}`,
			check: func(t *testing.T, s *model.AppSettings) {
				want := model.DefaultSettings()
				if s.Theme != want.Theme || s.RequestTimeoutSec != want.RequestTimeoutSec {
					t.Errorf("settings = %+v", s)
				}
			},
		},
		{
			name: "partial settings keeps defaults for absent keys",
			body: `{"settings":{"theme":"solarized"}}`,
			check: func(t *testing.T, s *model.AppSettings) {
				want := model.DefaultSettings()
				if s.Theme != "solarized" {
					t.Errorf("Theme = %q", s.Theme)
				}
				if s.RequestTimeoutSec != want.RequestTimeoutSec {
					t.Errorf("RequestTimeoutSec = %d want %d", s.RequestTimeoutSec, want.RequestTimeoutSec)
				}
			},
		},
		{
			name: "empty settings object keeps defaults",
			body: `{"settings":{}}`,
			check: func(t *testing.T, s *model.AppSettings) {
				want := model.DefaultSettings()
				if s.Theme != want.Theme {
					t.Errorf("Theme = %q want %q", s.Theme, want.Theme)
				}
			},
		},
		{
			name: "null settings restores defaults",
			body: `{"settings":null}`,
			check: func(t *testing.T, s *model.AppSettings) {
				want := model.DefaultSettings()
				if s.Theme != want.Theme {
					t.Errorf("Theme = %q want %q", s.Theme, want.Theme)
				}
			},
		},
		{
			name: "explicit zero value is preserved",
			body: `{"settings":{"ui_text_size":0,"request_timeout_sec":0}}`,
			check: func(t *testing.T, s *model.AppSettings) {
				if s.UITextSize != 0 || s.RequestTimeoutSec != 0 {
					t.Errorf("explicit zeros overwritten: %+v", s)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setupTempConfig(t)
			if err := os.WriteFile(StateFilePath(), []byte(c.body), 0644); err != nil {
				t.Fatal(err)
			}
			st := Load()
			if st.Settings == nil {
				t.Fatal("Settings nil")
			}
			c.check(t, st.Settings)
		})
	}
}
