package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/uorg-saver/easyjson/jlexer"
	"github.com/uorg-saver/easyjson/jwriter"
)

func TestExtRequest_PrePopulatedInterfaceFieldsAreReused(t *testing.T) {
	t.Run("easyjson-unmarshaler", func(t *testing.T) {
		r := ExtRequest{URL: &ExtBodyFile{}, Header: &ExtBodyFile{}}
		if err := r.UnmarshalJSON([]byte(`{"url":{"src":"u"},"header":{"src":"h"}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		u, ok := r.URL.(*ExtBodyFile)
		if !ok || u.Src != "u" {
			t.Errorf("URL = %#v, want *ExtBodyFile{Src:u}", r.URL)
		}
		h, ok := r.Header.(*ExtBodyFile)
		if !ok || h.Src != "h" {
			t.Errorf("Header = %#v, want *ExtBodyFile{Src:h}", r.Header)
		}
	})
	t.Run("json-unmarshaler", func(t *testing.T) {
		var raw, rawH json.RawMessage
		r := ExtRequest{URL: &raw, Header: &rawH}
		if err := r.UnmarshalJSON([]byte(`{"url":{"a":1},"header":[2]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if string(raw) != `{"a":1}` {
			t.Errorf("URL raw = %s", raw)
		}
		if string(rawH) != `[2]` {
			t.Errorf("Header raw = %s", rawH)
		}
	})
	t.Run("uppercase-keys", func(t *testing.T) {
		r := ExtRequest{URL: &ExtBodyFile{}, Header: &ExtBodyFile{}}
		if err := r.UnmarshalJSON([]byte(`{"URL":{"src":"u"},"HEADER":{"src":"h"}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if u, ok := r.URL.(*ExtBodyFile); !ok || u.Src != "u" {
			t.Errorf("URL = %#v", r.URL)
		}
		if h, ok := r.Header.(*ExtBodyFile); !ok || h.Src != "h" {
			t.Errorf("Header = %#v", r.Header)
		}
	})
	t.Run("uppercase-json-unmarshaler", func(t *testing.T) {
		var raw, rawH json.RawMessage
		r := ExtRequest{URL: &raw, Header: &rawH}
		if err := r.UnmarshalJSON([]byte(`{"URL":{"a":1},"HEADER":[2]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if string(raw) != `{"a":1}` || string(rawH) != `[2]` {
			t.Errorf("URL = %s, Header = %s", raw, rawH)
		}
	})
	t.Run("marshal-easyjson-marshaler", func(t *testing.T) {
		r := ExtRequest{URL: ExtBodyFile{Src: "u"}, Header: ExtBodyFile{Content: "h"}}
		data, err := r.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		want := `{"method":"","url":{"src":"u"},"header":{"content":"h"},"body":{}}`
		if string(data) != want {
			t.Errorf("got %s, want %s", data, want)
		}
	})
}

func TestExtFormPart_PrePopulatedSrcIsReused(t *testing.T) {
	t.Run("easyjson-unmarshaler", func(t *testing.T) {
		p := ExtFormPart{Src: &ExtBodyFile{}}
		if err := p.UnmarshalJSON([]byte(`{"key":"k","src":{"src":"inner"}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		s, ok := p.Src.(*ExtBodyFile)
		if !ok || s.Src != "inner" {
			t.Errorf("Src = %#v", p.Src)
		}
	})
	t.Run("json-unmarshaler-uppercase", func(t *testing.T) {
		var raw json.RawMessage
		p := ExtFormPart{Src: &raw}
		if err := p.UnmarshalJSON([]byte(`{"key":"k","SRC":["a"]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if string(raw) != `["a"]` {
			t.Errorf("Src raw = %s", raw)
		}
	})
	t.Run("easyjson-unmarshaler-uppercase", func(t *testing.T) {
		p := ExtFormPart{Src: &ExtBodyFile{}}
		if err := p.UnmarshalJSON([]byte(`{"KEY":"k","SRC":{"src":"inner"}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if s, ok := p.Src.(*ExtBodyFile); !ok || s.Src != "inner" {
			t.Errorf("Src = %#v", p.Src)
		}
	})
	t.Run("marshal-marshalers", func(t *testing.T) {
		easy := ExtFormPart{Key: "k", Src: ExtBodyFile{Src: "p"}}
		data, err := easy.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if string(data) != `{"key":"k","src":{"src":"p"}}` {
			t.Errorf("got %s", data)
		}
		std := ExtFormPart{Key: "k", Src: json.RawMessage(`["a","b"]`)}
		data, err = std.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if string(data) != `{"key":"k","src":["a","b"]}` {
			t.Errorf("got %s", data)
		}
	})
}

func TestExtBody_OptionValueMarshalers(t *testing.T) {
	cases := []struct {
		name string
		in   ExtBody
		want string
	}{
		{"easyjson-marshaler", ExtBody{Options: map[string]any{"raw": ExtBodyFile{Src: "p"}}}, `{"options":{"raw":{"src":"p"}}}`},
		{"json-marshaler", ExtBody{Options: map[string]any{"raw": json.RawMessage(`{"language":"json"}`)}}, `{"options":{"raw":{"language":"json"}}}`},
		{"nil-value", ExtBody{Options: map[string]any{"nil": nil}}, `{"options":{"nil":null}}`},
		{"plain-value", ExtBody{Options: map[string]any{"n": 1}}, `{"options":{"n":1}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := c.in.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(data) != c.want {
				t.Errorf("got %s, want %s", data, c.want)
			}
		})
	}
}

func TestCodec_UppercaseKeysWithContainerEdgeCases(t *testing.T) {
	t.Run("body-upper-empty-and-null", func(t *testing.T) {
		b := ExtBody{URLEncoded: []ExtKVPart{{Key: "old"}}, FormData: []ExtFormPart{{Key: "old"}}, File: &ExtBodyFile{Src: "old"}}
		if err := b.UnmarshalJSON([]byte(`{"URLENCODED":[],"FORMDATA":[],"OPTIONS":{}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if len(b.URLEncoded) != 0 || len(b.FormData) != 0 || b.Options != nil {
			t.Errorf("got %+v", b)
		}
		if err := b.UnmarshalJSON([]byte(`{"URLENCODED":null,"FORMDATA":null,"FILE":null}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if b.URLEncoded != nil || b.FormData != nil || b.File != nil {
			t.Errorf("got %+v, want nil containers", b)
		}
	})

	t.Run("body-upper-populated", func(t *testing.T) {
		b := ExtBody{URLEncoded: []ExtKVPart{{Key: "old1"}, {Key: "old2"}}, FormData: []ExtFormPart{{Key: "old1"}, {Key: "old2"}}, File: &ExtBodyFile{Src: "old"}}
		in := `{"MODE":"raw","RAW":"r","DISABLED":true,"URLENCODED":[null,{"key":"n"}],"FORMDATA":[null,{"key":"n"}],"FILE":{"src":"n"},"OPTIONS":{"a":1}}`
		if err := b.UnmarshalJSON([]byte(in)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if b.Mode != "raw" || b.Raw != "r" || !b.Disabled {
			t.Errorf("scalars = %+v", b)
		}
		if len(b.URLEncoded) != 2 || b.URLEncoded[1].Key != "n" {
			t.Errorf("URLEncoded = %#v", b.URLEncoded)
		}
		if len(b.FormData) != 2 || b.FormData[1].Key != "n" {
			t.Errorf("FormData = %#v", b.FormData)
		}
		if b.File == nil || b.File.Src != "n" || len(b.Options) != 1 {
			t.Errorf("got %+v", b)
		}
	})

	t.Run("body-upper-empty-into-nil", func(t *testing.T) {
		var b ExtBody
		if err := b.UnmarshalJSON([]byte(`{"URLENCODED":[],"FORMDATA":[]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if b.URLEncoded == nil || b.FormData == nil {
			t.Errorf("want empty non-nil slices, got %+v", b)
		}
	})

	t.Run("item-upper-containers", func(t *testing.T) {
		it := ExtItem{Item: []ExtItem{{Name: "a"}, {Name: "b"}}}
		if err := it.UnmarshalJSON([]byte(`{"NAME":"n","ITEM":[null,{"name":"c"}],"REQUEST":{"method":"GET"}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if it.Name != "n" || len(it.Item) != 2 || it.Item[1].Name != "c" || string(it.Request) != `{"method":"GET"}` {
			t.Errorf("got %+v", it)
		}
		if err := it.UnmarshalJSON([]byte(`{"ITEM":null}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if it.Item != nil {
			t.Errorf("Item = %#v, want nil", it.Item)
		}
		var empty ExtItem
		if err := empty.UnmarshalJSON([]byte(`{"ITEM":[]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if empty.Item == nil || len(empty.Item) != 0 {
			t.Errorf("Item = %#v, want empty non-nil", empty.Item)
		}
	})

	t.Run("collection-upper-containers", func(t *testing.T) {
		c := ExtCollection{Item: []ExtItem{{Name: "a"}, {Name: "b"}}}
		if err := c.UnmarshalJSON([]byte(`{"INFO":{"name":"C"},"ITEM":[null,{"name":"n"}]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if c.Info.Name != "C" || len(c.Item) != 2 || c.Item[1].Name != "n" {
			t.Errorf("got %+v", c)
		}
		if err := c.UnmarshalJSON([]byte(`{"ITEM":null,"INFO":null}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if c.Item != nil {
			t.Errorf("Item = %#v, want nil", c.Item)
		}
		var empty ExtCollection
		if err := empty.UnmarshalJSON([]byte(`{"ITEM":[]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if empty.Item == nil || len(empty.Item) != 0 {
			t.Errorf("Item = %#v, want empty non-nil", empty.Item)
		}
	})

	t.Run("environment-upper-containers", func(t *testing.T) {
		e := ExtEnvironment{Values: []ExtEnvVar{{Key: "a"}, {Key: "b"}}}
		if err := e.UnmarshalJSON([]byte(`{"NAME":"E","VALUES":[null,{"KEY":"n","VALUE":"v"}],"HIGHLIGHT_COLOR":"#f00"}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if e.Name != "E" || len(e.Values) != 2 || e.Values[1].Key != "n" || e.HighlightColor != "#f00" {
			t.Errorf("got %+v", e)
		}
		if err := e.UnmarshalJSON([]byte(`{"VALUES":null}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if e.Values != nil {
			t.Errorf("Values = %#v, want nil", e.Values)
		}
		var empty ExtEnvironment
		if err := empty.UnmarshalJSON([]byte(`{"VALUES":[]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if empty.Values == nil || len(empty.Values) != 0 {
			t.Errorf("Values = %#v, want empty non-nil", empty.Values)
		}
	})

	t.Run("settings-upper-containers", func(t *testing.T) {
		s := AppSettings{DefaultHeaders: []DefaultHeader{{Key: "a"}, {Key: "b"}}, CustomThemes: []CustomTheme{{ID: "a"}, {ID: "b"}}}
		in := `{"DEFAULT_HEADERS":[null,{"key":"n"}],"CUSTOM_THEMES":[null,{"id":"n"}],"SYNTAX_OVERRIDES":{"d":null},"THEME_OVERRIDES":{"d":{"bg":"#1"}}}`
		if err := s.UnmarshalJSON([]byte(in)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if len(s.DefaultHeaders) != 2 || s.DefaultHeaders[1].Key != "n" {
			t.Errorf("DefaultHeaders = %#v", s.DefaultHeaders)
		}
		if len(s.CustomThemes) != 2 || s.CustomThemes[1].ID != "n" {
			t.Errorf("CustomThemes = %#v", s.CustomThemes)
		}
		if s.ThemeOverrides["d"].Bg != "#1" {
			t.Errorf("ThemeOverrides = %#v", s.ThemeOverrides)
		}
		if err := s.UnmarshalJSON([]byte(`{"DEFAULT_HEADERS":null,"CUSTOM_THEMES":null,"SYNTAX_OVERRIDES":{},"THEME_OVERRIDES":{}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if s.DefaultHeaders != nil || s.CustomThemes != nil || s.SyntaxOverrides != nil || s.ThemeOverrides != nil {
			t.Errorf("got %+v, want nil containers", s)
		}
		var empty AppSettings
		if err := empty.UnmarshalJSON([]byte(`{"DEFAULT_HEADERS":[],"CUSTOM_THEMES":[]}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if empty.DefaultHeaders == nil || len(empty.DefaultHeaders) != 0 {
			t.Errorf("DefaultHeaders = %#v, want empty non-nil", empty.DefaultHeaders)
		}
		if empty.CustomThemes == nil || len(empty.CustomThemes) != 0 {
			t.Errorf("CustomThemes = %#v, want empty non-nil", empty.CustomThemes)
		}
	})

	t.Run("custom-theme-upper", func(t *testing.T) {
		var c CustomTheme
		if err := c.UnmarshalJSON([]byte(`{"ID":"i","NAME":"n","BASED_ON":"dark","PALETTE":{"bg":"#1"},"SYNTAX":{"key":"#2"}}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if c.ID != "i" || c.Name != "n" || c.BasedOn != "dark" || c.Palette.Bg != "#1" || c.Syntax.Key != "#2" {
			t.Errorf("got %+v", c)
		}
		var nulled CustomTheme
		if err := nulled.UnmarshalJSON([]byte(`{"PALETTE":null,"SYNTAX":null}`)); err != nil {
			t.Fatalf("UnmarshalJSON: %v", err)
		}
		if nulled.Palette != (ThemeColorOverride{}) || nulled.Syntax != (ThemeSyntaxOverride{}) {
			t.Errorf("got %+v", nulled)
		}
	})
}

type codecPair interface {
	json.Marshaler
	json.Unmarshaler
}

func marshalEasy(t *testing.T, v interface{ MarshalEasyJSON(*jwriter.Writer) }, flags jwriter.Flags) []byte {
	t.Helper()
	w := jwriter.Writer{Flags: flags}
	v.MarshalEasyJSON(&w)
	if w.Error != nil {
		t.Fatalf("MarshalEasyJSON: %v", w.Error)
	}
	data, err := w.BuildBytes()
	if err != nil {
		t.Fatalf("BuildBytes: %v", err)
	}
	return data
}

func unmarshalEasy(t *testing.T, v interface{ UnmarshalEasyJSON(*jlexer.Lexer) }, data []byte) error {
	t.Helper()
	l := jlexer.Lexer{Data: data}
	v.UnmarshalEasyJSON(&l)
	return l.Error()
}

func upperKeys(t *testing.T, data []byte) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("upperKeys: %v", err)
	}
	return mustJSON(t, walkUpper(v))
}

func walkUpper(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[strings.ToUpper(k)] = walkUpper(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = walkUpper(val)
		}
		return out
	default:
		return v
	}
}

func nullValues(t *testing.T, data []byte) []byte {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("nullValues: %v", err)
	}
	out := make(map[string]any, len(m))
	for k := range m {
		out[k] = nil
	}
	return mustJSON(t, out)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("mustJSON: %v", err)
	}
	return data
}

func fullSamples() map[string]func() codecPair {
	return map[string]func() codecPair{
		"ThemeSyntaxOverride": func() codecPair {
			return &ThemeSyntaxOverride{
				Plain: "#1", String: "#2", Number: "#3", Bool: "#4", Null: "#5",
				Key: "#6", Punctuation: "#7", Operator: "#8", Keyword: "#9",
				Type: "#a", Comment: "#b", Bracket0: "#c", Bracket1: "#d", Bracket2: "#e",
			}
		},
		"ThemeColorOverride": func() codecPair {
			v := &ThemeColorOverride{}
			rv := reflect.ValueOf(v).Elem()
			for i := 0; i < rv.NumField(); i++ {
				rv.Field(i).SetString("#" + rv.Type().Field(i).Name)
			}
			return v
		},
		"DefaultHeader": func() codecPair { return &DefaultHeader{Key: "X-A", Value: "b"} },
		"CustomTheme": func() codecPair {
			return &CustomTheme{
				ID: "id", Name: "name", BasedOn: "dark",
				Palette: ThemeColorOverride{Bg: "#000", Fg: "#fff"},
				Syntax:  ThemeSyntaxOverride{Key: "#0f0"},
			}
		},
		"AppSettings":       func() codecPair { v := fullAppSettings(); return &v },
		"ExtKVPart":         func() codecPair { return &ExtKVPart{Key: "k", Value: "v", Disabled: true} },
		"ExtFormPart":       func() codecPair { return &ExtFormPart{Key: "k", Value: "v", Type: "file", Src: "p", Disabled: true} },
		"ExtBodyFile":       func() codecPair { return &ExtBodyFile{Src: "s", Content: "c"} },
		"ExtBody":           func() codecPair { v := fullExtBody(); return &v },
		"ExtCollectionInfo": func() codecPair { return &ExtCollectionInfo{Name: "n"} },
		"ExtItem": func() codecPair {
			return &ExtItem{Name: "n", Item: []ExtItem{{Name: "c"}}, Request: json.RawMessage(`{"method":"GET"}`)}
		},
		"ExtCollection": func() codecPair {
			return &ExtCollection{Info: ExtCollectionInfo{Name: "c"}, Item: []ExtItem{{Name: "i"}}}
		},
		"ExtRequest": func() codecPair {
			return &ExtRequest{Method: "POST", URL: "http://x", Header: []any{"h"}, Body: ExtBody{Mode: "raw", Raw: "b"}}
		},
		"ExtEnvironment": func() codecPair {
			return &ExtEnvironment{Name: "E", Values: []ExtEnvVar{{Key: "k", Value: "v"}}, HighlightColor: "#f00"}
		},
		"ExtEnvVar": func() codecPair { return &ExtEnvVar{Key: "k", Value: "v"} },
		"EnvVar":    func() codecPair { return &EnvVar{Key: "k", Value: "v"} },
	}
}

func fullExtBody() ExtBody {
	return ExtBody{
		Mode:       "raw",
		Raw:        "payload",
		URLEncoded: []ExtKVPart{{Key: "a", Value: "1"}, {Key: "b", Value: "2", Disabled: true}},
		FormData:   []ExtFormPart{{Key: "f", Value: "v"}, {Key: "g", Type: "file", Src: "p", Disabled: true}},
		File:       &ExtBodyFile{Src: "s", Content: "c"},
		Disabled:   true,
		Options:    map[string]any{"raw": map[string]any{"language": "json"}},
	}
}

func TestCodec_RoundTrip(t *testing.T) {
	for name, mk := range fullSamples() {
		t.Run(name, func(t *testing.T) {
			src := mk()
			data, err := src.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if !json.Valid(data) {
				t.Fatalf("invalid JSON: %s", data)
			}
			dst := mk()
			reflect.ValueOf(dst).Elem().Set(reflect.Zero(reflect.TypeOf(dst).Elem()))
			if err := dst.UnmarshalJSON(data); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", data, err)
			}
			if !reflect.DeepEqual(dst, src) {
				t.Errorf("round-trip mismatch\n json %s\n got  %+v\n want %+v", data, dst, src)
			}
		})
	}
}

func TestCodec_EasyJSONMatchesJSON(t *testing.T) {
	for name, mk := range fullSamples() {
		t.Run(name, func(t *testing.T) {
			src := mk()
			want, err := src.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			ew, ok := src.(interface{ MarshalEasyJSON(*jwriter.Writer) })
			if !ok {
				t.Fatalf("%s is not an easyjson Marshaler", name)
			}
			got := marshalEasy(t, ew, 0)
			if string(got) != string(want) {
				t.Errorf("MarshalEasyJSON = %s, MarshalJSON = %s", got, want)
			}
			er, ok := src.(interface{ UnmarshalEasyJSON(*jlexer.Lexer) })
			if !ok {
				t.Fatalf("%s is not an easyjson Unmarshaler", name)
			}
			dst := mk()
			reflect.ValueOf(dst).Elem().Set(reflect.Zero(reflect.TypeOf(dst).Elem()))
			er = dst.(interface{ UnmarshalEasyJSON(*jlexer.Lexer) })
			if err := unmarshalEasy(t, er, want); err != nil {
				t.Fatalf("UnmarshalEasyJSON: %v", err)
			}
			if !reflect.DeepEqual(dst, src) {
				t.Errorf("easyjson round-trip mismatch\n got  %+v\n want %+v", dst, src)
			}
		})
	}
}

func TestCodec_ZeroValueMarshals(t *testing.T) {
	want := map[string]string{
		"ThemeSyntaxOverride": `{}`,
		"ThemeColorOverride":  `{}`,
		"DefaultHeader":       `{"key":"","value":""}`,
		"ExtKVPart":           `{"key":"","value":""}`,
		"ExtFormPart":         `{"key":""}`,
		"ExtBodyFile":         `{}`,
		"ExtBody":             `{}`,
		"ExtCollectionInfo":   `{"name":""}`,
		"ExtItem":             `{"name":"","item":null,"request":null}`,
		"ExtCollection":       `{"info":{"name":""},"item":null}`,
		"ExtEnvVar":           `{"key":"","value":""}`,
		"EnvVar":              `{"key":"","value":""}`,
		"ExtEnvironment":      `{"name":"","values":null}`,
		"ExtRequest":          `{"method":"","url":null,"header":null,"body":{}}`,
		"CustomTheme":         `{"id":"","name":"","palette":{},"syntax":{}}`,
	}
	samples := fullSamples()
	for name, expect := range want {
		t.Run(name, func(t *testing.T) {
			mk, ok := samples[name]
			if !ok {
				t.Fatalf("no sample for %s", name)
			}
			zero := mk()
			reflect.ValueOf(zero).Elem().Set(reflect.Zero(reflect.TypeOf(zero).Elem()))
			data, err := zero.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(data) != expect {
				t.Errorf("zero %s = %s, want %s", name, data, expect)
			}
		})
	}
}

func TestCodec_CaseInsensitiveKeys(t *testing.T) {
	for name, mk := range fullSamples() {
		t.Run(name, func(t *testing.T) {
			src := mk()
			data, err := src.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			shouted := upperKeys(t, data)
			dst := mk()
			reflect.ValueOf(dst).Elem().Set(reflect.Zero(reflect.TypeOf(dst).Elem()))
			if err := dst.UnmarshalJSON(shouted); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", shouted, err)
			}
			again, err := dst.MarshalJSON()
			if err != nil {
				t.Fatalf("re-MarshalJSON: %v", err)
			}
			if string(again) == string(mustZeroJSON(t, mk)) && string(data) != string(mustZeroJSON(t, mk)) {
				t.Errorf("uppercase keys were all ignored for %s: %s", name, shouted)
			}
		})
	}
}

func mustZeroJSON(t *testing.T, mk func() codecPair) []byte {
	t.Helper()
	zero := mk()
	reflect.ValueOf(zero).Elem().Set(reflect.Zero(reflect.TypeOf(zero).Elem()))
	data, err := zero.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	return data
}

func TestCodec_NullFieldValuesAreSkipped(t *testing.T) {
	for name, mk := range fullSamples() {
		t.Run(name, func(t *testing.T) {
			src := mk()
			data, err := src.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			for _, variant := range [][]byte{nullValues(t, data), upperKeys(t, nullValues(t, data))} {
				dst := mk()
				reflect.ValueOf(dst).Elem().Set(reflect.Zero(reflect.TypeOf(dst).Elem()))
				if err := dst.UnmarshalJSON(variant); err != nil {
					t.Fatalf("UnmarshalJSON(%s): %v", variant, err)
				}
				got, err := dst.MarshalJSON()
				if err != nil {
					t.Fatalf("MarshalJSON: %v", err)
				}
				if string(got) != string(mustZeroJSON(t, mk)) {
					t.Errorf("null values changed state\n json %s\n got  %s\n want %s", variant, got, mustZeroJSON(t, mk))
				}
			}
		})
	}
}

func TestCodec_NullDocumentLeavesValueUntouched(t *testing.T) {
	for name, mk := range fullSamples() {
		t.Run(name, func(t *testing.T) {
			dst := mk()
			before, err := dst.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if err := dst.UnmarshalJSON([]byte("null")); err != nil {
				t.Fatalf("UnmarshalJSON(null): %v", err)
			}
			after, err := dst.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(before) != string(after) {
				t.Errorf("null document mutated value: %s -> %s", before, after)
			}
		})
	}
}

func TestCodec_UnknownKeysIgnored(t *testing.T) {
	junk := `"zz_unknown":{"deep":[1,[2,{"x":null}],"s"],"more":{"a":true}},"zz_other":[]`
	for name, mk := range fullSamples() {
		t.Run(name, func(t *testing.T) {
			src := mk()
			data, err := src.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			mixed := []byte(`{` + junk + `,` + string(data[1:]))
			dst := mk()
			reflect.ValueOf(dst).Elem().Set(reflect.Zero(reflect.TypeOf(dst).Elem()))
			if err := dst.UnmarshalJSON(mixed); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", mixed, err)
			}
			if !reflect.DeepEqual(dst, src) {
				t.Errorf("unknown keys perturbed decode\n got  %+v\n want %+v", dst, src)
			}
		})
	}
}

func TestCodec_MalformedInputReportsError(t *testing.T) {
	cases := []struct {
		name string
		mk   func() codecPair
		in   string
	}{
		{"body-truncated", func() codecPair { return &ExtBody{} }, `{"mode":`},
		{"body-wrong-scalar", func() codecPair { return &ExtBody{} }, `{"mode":123}`},
		{"body-array-document", func() codecPair { return &ExtBody{} }, `[]`},
		{"body-trailing-garbage", func() codecPair { return &ExtBody{} }, `{"raw":"a"} junk`},
		{"settings-string-for-int", func() codecPair { return &AppSettings{} }, `{"ui_text_size":"14"}`},
		{"settings-float-for-int", func() codecPair { return &AppSettings{} }, `{"ui_text_size":14.5}`},
		{"settings-bad-bool", func() codecPair { return &AppSettings{} }, `{"verify_ssl":"yes"}`},
		{"item-truncated-request", func() codecPair { return &ExtItem{} }, `{"request":{"a":`},
		{"collection-bad-item", func() codecPair { return &ExtCollection{} }, `{"item":{}}`},
		{"env-bad-values", func() codecPair { return &ExtEnvironment{} }, `{"values":"nope"}`},
		{"header-unterminated", func() codecPair { return &DefaultHeader{} }, `{"key":"a`},
		{"empty-document", func() codecPair { return &ExtBody{} }, ``},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.mk().UnmarshalJSON([]byte(c.in)); err == nil {
				t.Errorf("UnmarshalJSON(%q) = nil error, want error", c.in)
			}
		})
	}
}

func TestExtBody_ContainerEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		check func(t *testing.T, b ExtBody)
	}{
		{"empty-object", `{}`, func(t *testing.T, b ExtBody) {
			if !reflect.DeepEqual(b, ExtBody{}) {
				t.Errorf("got %+v, want zero", b)
			}
		}},
		{"empty-arrays", `{"urlencoded":[],"formdata":[]}`, func(t *testing.T, b ExtBody) {
			if b.URLEncoded == nil || len(b.URLEncoded) != 0 {
				t.Errorf("URLEncoded = %#v, want empty non-nil", b.URLEncoded)
			}
			if b.FormData == nil || len(b.FormData) != 0 {
				t.Errorf("FormData = %#v, want empty non-nil", b.FormData)
			}
		}},
		{"null-arrays", `{"urlencoded":null,"formdata":null,"file":null}`, func(t *testing.T, b ExtBody) {
			if b.URLEncoded != nil || b.FormData != nil || b.File != nil {
				t.Errorf("got %+v, want nil containers", b)
			}
		}},
		{"null-elements", `{"urlencoded":[null],"formdata":[null]}`, func(t *testing.T, b ExtBody) {
			if len(b.URLEncoded) != 1 || !reflect.DeepEqual(b.URLEncoded[0], ExtKVPart{}) {
				t.Errorf("URLEncoded = %#v, want one zero element", b.URLEncoded)
			}
			if len(b.FormData) != 1 || b.FormData[0].Key != "" {
				t.Errorf("FormData = %#v, want one zero element", b.FormData)
			}
		}},
		{"empty-options", `{"options":{}}`, func(t *testing.T, b ExtBody) {
			if b.Options != nil {
				t.Errorf("Options = %#v, want nil for empty object", b.Options)
			}
		}},
		{"options-values", `{"options":{"raw":{"language":"json"},"n":1,"b":true,"s":"x","z":null,"a":[1,2]}}`, func(t *testing.T, b ExtBody) {
			if len(b.Options) != 6 {
				t.Fatalf("Options = %#v, want 6 entries", b.Options)
			}
			if b.Options["z"] != nil {
				t.Errorf("Options[z] = %#v, want nil", b.Options["z"])
			}
			if b.Options["s"] != "x" {
				t.Errorf("Options[s] = %#v", b.Options["s"])
			}
		}},
		{"file-object", `{"file":{"src":"p","content":"c"}}`, func(t *testing.T, b ExtBody) {
			if b.File == nil || b.File.Src != "p" || b.File.Content != "c" {
				t.Errorf("File = %+v", b.File)
			}
		}},
		{"unicode-raw", `{"raw":"日本語 😀 \u0000 tail"}`, func(t *testing.T, b ExtBody) {
			if !strings.Contains(b.Raw, "日本語") {
				t.Errorf("Raw = %q", b.Raw)
			}
			if !strings.Contains(b.Raw, "\x00") {
				t.Errorf("Raw lost NUL: %q", b.Raw)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b ExtBody
			if err := b.UnmarshalJSON([]byte(c.in)); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", c.in, err)
			}
			c.check(t, b)
		})
	}
}

func TestExtBody_DecodeIntoReusedValueResetsSlices(t *testing.T) {
	b := ExtBody{
		Mode:       "raw",
		URLEncoded: []ExtKVPart{{Key: "old1"}, {Key: "old2"}, {Key: "old3"}},
		FormData:   []ExtFormPart{{Key: "old1"}, {Key: "old2"}},
		File:       &ExtBodyFile{Src: "old"},
	}
	if err := b.UnmarshalJSON([]byte(`{"urlencoded":[{"key":"new"}],"formdata":[{"key":"new"}],"file":{"src":"new"}}`)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(b.URLEncoded) != 1 || b.URLEncoded[0].Key != "new" {
		t.Errorf("URLEncoded = %#v", b.URLEncoded)
	}
	if len(b.FormData) != 1 || b.FormData[0].Key != "new" {
		t.Errorf("FormData = %#v", b.FormData)
	}
	if b.File == nil || b.File.Src != "new" {
		t.Errorf("File = %+v", b.File)
	}
	if b.Mode != "raw" {
		t.Errorf("Mode = %q, absent key must not clear existing value", b.Mode)
	}
}

func TestExtItem_NestedAndReuse(t *testing.T) {
	depth := 40
	src := strings.Repeat(`{"item":[`, depth) + `{"name":"leaf","request":{"method":"GET"}}` + strings.Repeat(`]}`, depth)
	var it ExtItem
	if err := it.UnmarshalJSON([]byte(src)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	cur := &it
	for i := 0; i < depth; i++ {
		if len(cur.Item) != 1 {
			t.Fatalf("depth %d: len(Item) = %d", i, len(cur.Item))
		}
		cur = &cur.Item[0]
	}
	if cur.Name != "leaf" || string(cur.Request) != `{"method":"GET"}` {
		t.Errorf("leaf = %+v", cur)
	}

	reused := ExtItem{Item: []ExtItem{{Name: "a"}, {Name: "b"}, {Name: "c"}}}
	if err := reused.UnmarshalJSON([]byte(`{"item":[{"name":"z"}]}`)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(reused.Item) != 1 || reused.Item[0].Name != "z" {
		t.Errorf("reused.Item = %#v", reused.Item)
	}

	var empty ExtItem
	if err := empty.UnmarshalJSON([]byte(`{"item":[]}`)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if empty.Item == nil || len(empty.Item) != 0 {
		t.Errorf("Item = %#v, want empty non-nil", empty.Item)
	}

	var nulled ExtItem
	nulled.Item = []ExtItem{{Name: "x"}}
	if err := nulled.UnmarshalJSON([]byte(`{"item":null}`)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if nulled.Item != nil {
		t.Errorf("Item = %#v, want nil", nulled.Item)
	}
}

func TestExtItem_NilSliceAsEmptyFlag(t *testing.T) {
	it := ExtItem{Name: "n"}
	got := marshalEasy(t, it, jwriter.NilSliceAsEmpty)
	if !strings.Contains(string(got), `"item":[]`) {
		t.Errorf("with NilSliceAsEmpty got %s, want empty array for item", got)
	}
	plain := marshalEasy(t, it, 0)
	if !strings.Contains(string(plain), `"item":null`) {
		t.Errorf("without flags got %s, want null for item", plain)
	}

	c := ExtCollection{Info: ExtCollectionInfo{Name: "c"}}
	gotC := marshalEasy(t, c, jwriter.NilSliceAsEmpty)
	if !strings.Contains(string(gotC), `"item":[]`) {
		t.Errorf("collection with NilSliceAsEmpty got %s", gotC)
	}

	e := ExtEnvironment{Name: "e"}
	gotE := marshalEasy(t, e, jwriter.NilSliceAsEmpty)
	if !strings.Contains(string(gotE), `"values":[]`) {
		t.Errorf("environment with NilSliceAsEmpty got %s", gotE)
	}
}

func TestExtRequest_URLAndHeaderShapes(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		verify func(t *testing.T, r ExtRequest)
	}{
		{"string-url", `{"method":"GET","url":"https://example.com"}`, func(t *testing.T, r ExtRequest) {
			if r.URL != "https://example.com" {
				t.Errorf("URL = %#v", r.URL)
			}
		}},
		{"object-url", `{"url":{"raw":"https://x/y","host":["x"],"path":["y"]}}`, func(t *testing.T, r ExtRequest) {
			m, ok := r.URL.(map[string]any)
			if !ok {
				t.Fatalf("URL = %#v, want map", r.URL)
			}
			if m["raw"] != "https://x/y" {
				t.Errorf("URL.raw = %#v", m["raw"])
			}
		}},
		{"null-url-and-header", `{"url":null,"header":null}`, func(t *testing.T, r ExtRequest) {
			if r.URL != nil || r.Header != nil {
				t.Errorf("URL = %#v, Header = %#v, want nil", r.URL, r.Header)
			}
		}},
		{"header-array", `{"header":[{"key":"A","value":"1"}]}`, func(t *testing.T, r ExtRequest) {
			arr, ok := r.Header.([]any)
			if !ok || len(arr) != 1 {
				t.Fatalf("Header = %#v", r.Header)
			}
		}},
		{"header-string", `{"header":"A: 1"}`, func(t *testing.T, r ExtRequest) {
			if r.Header != "A: 1" {
				t.Errorf("Header = %#v", r.Header)
			}
		}},
		{"nested-body", `{"body":{"mode":"formdata","formdata":[{"key":"f","type":"file","src":"p"}]}}`, func(t *testing.T, r ExtRequest) {
			if r.Body.Mode != "formdata" || len(r.Body.FormData) != 1 || r.Body.FormData[0].Src != "p" {
				t.Errorf("Body = %+v", r.Body)
			}
		}},
		{"null-body", `{"body":null}`, func(t *testing.T, r ExtRequest) {
			if !reflect.DeepEqual(r.Body, ExtBody{}) {
				t.Errorf("Body = %+v, want zero", r.Body)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r ExtRequest
			if err := r.UnmarshalJSON([]byte(c.in)); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", c.in, err)
			}
			c.verify(t, r)
		})
	}
}

func TestExtFormPart_SrcShapes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want any
	}{
		{"string", `{"key":"f","src":"C:/stub/b.txt"}`, "C:/stub/b.txt"},
		{"null", `{"key":"f","src":null}`, nil},
		{"array", `{"key":"f","src":["a","b"]}`, []any{"a", "b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var p ExtFormPart
			if err := p.UnmarshalJSON([]byte(c.in)); err != nil {
				t.Fatalf("UnmarshalJSON: %v", err)
			}
			if !reflect.DeepEqual(p.Src, c.want) {
				t.Errorf("Src = %#v, want %#v", p.Src, c.want)
			}
		})
	}
}

func TestExtCollection_Decode(t *testing.T) {
	src := `{
		"info": {"name": "Coll", "_postman_id": "abc", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
		"item": [
			{"name": "req", "request": {"method": "GET", "url": "https://example.com"}},
			{"name": "folder", "item": [{"name": "nested", "request": {"method": "POST"}}]},
			null
		],
		"variable": [{"key": "v", "value": "1"}]
	}`
	var c ExtCollection
	if err := c.UnmarshalJSON([]byte(src)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if c.Info.Name != "Coll" {
		t.Errorf("Info.Name = %q", c.Info.Name)
	}
	if len(c.Item) != 3 {
		t.Fatalf("len(Item) = %d", len(c.Item))
	}
	if c.Item[0].Name != "req" || len(c.Item[0].Request) == 0 {
		t.Errorf("Item[0] = %+v", c.Item[0])
	}
	if len(c.Item[1].Item) != 1 || c.Item[1].Item[0].Name != "nested" {
		t.Errorf("Item[1] = %+v", c.Item[1])
	}
	if c.Item[2].Name != "" || c.Item[2].Item != nil {
		t.Errorf("null element should be zero: %+v", c.Item[2])
	}

	var req ExtRequest
	if err := req.UnmarshalJSON(c.Item[0].Request); err != nil {
		t.Fatalf("nested request: %v", err)
	}
	if req.Method != "GET" || req.URL != "https://example.com" {
		t.Errorf("nested request = %+v", req)
	}
}

func TestExtCollection_ReuseResetsItems(t *testing.T) {
	c := ExtCollection{Item: []ExtItem{{Name: "a"}, {Name: "b"}}}
	if err := c.UnmarshalJSON([]byte(`{"item":[{"name":"z"}]}`)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(c.Item) != 1 || c.Item[0].Name != "z" {
		t.Errorf("Item = %#v", c.Item)
	}
	if err := c.UnmarshalJSON([]byte(`{"item":null}`)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if c.Item != nil {
		t.Errorf("Item = %#v, want nil", c.Item)
	}
}

func TestExtBodyFile_Omitempty(t *testing.T) {
	cases := []struct {
		in   ExtBodyFile
		want string
	}{
		{ExtBodyFile{}, `{}`},
		{ExtBodyFile{Src: "s"}, `{"src":"s"}`},
		{ExtBodyFile{Content: "c"}, `{"content":"c"}`},
		{ExtBodyFile{Src: "s", Content: "c"}, `{"src":"s","content":"c"}`},
	}
	for _, c := range cases {
		data, err := c.in.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if string(data) != c.want {
			t.Errorf("%+v marshalled to %s, want %s", c.in, data, c.want)
		}
	}
}

func TestExtKVPart_Omitempty(t *testing.T) {
	cases := []struct {
		in   ExtKVPart
		want string
	}{
		{ExtKVPart{}, `{"key":"","value":""}`},
		{ExtKVPart{Key: "k", Value: "v"}, `{"key":"k","value":"v"}`},
		{ExtKVPart{Key: "k", Disabled: true}, `{"key":"k","value":"","disabled":true}`},
	}
	for _, c := range cases {
		data, err := c.in.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if string(data) != c.want {
			t.Errorf("%+v marshalled to %s, want %s", c.in, data, c.want)
		}
	}
}

func TestExtFormPart_Omitempty(t *testing.T) {
	cases := []struct {
		in   ExtFormPart
		want string
	}{
		{ExtFormPart{}, `{"key":""}`},
		{ExtFormPart{Key: "k"}, `{"key":"k"}`},
		{ExtFormPart{Key: "k", Value: "v"}, `{"key":"k","value":"v"}`},
		{ExtFormPart{Key: "k", Type: "file", Src: "p"}, `{"key":"k","type":"file","src":"p"}`},
		{ExtFormPart{Key: "k", Disabled: true}, `{"key":"k","disabled":true}`},
	}
	for _, c := range cases {
		data, err := c.in.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if string(data) != c.want {
			t.Errorf("%+v marshalled to %s, want %s", c.in, data, c.want)
		}
	}
}

func TestExtBody_MarshalOmitempty(t *testing.T) {
	cases := []struct {
		name string
		in   ExtBody
		want string
	}{
		{"zero", ExtBody{}, `{}`},
		{"mode-only", ExtBody{Mode: "none"}, `{"mode":"none"}`},
		{"raw-only", ExtBody{Raw: "x"}, `{"raw":"x"}`},
		{"urlencoded-only", ExtBody{URLEncoded: []ExtKVPart{{Key: "a", Value: "1"}}}, `{"urlencoded":[{"key":"a","value":"1"}]}`},
		{"formdata-only", ExtBody{FormData: []ExtFormPart{{Key: "a"}}}, `{"formdata":[{"key":"a"}]}`},
		{"file-only", ExtBody{File: &ExtBodyFile{Src: "p"}}, `{"file":{"src":"p"}}`},
		{"disabled-only", ExtBody{Disabled: true}, `{"disabled":true}`},
		{"empty-slices-omitted", ExtBody{URLEncoded: []ExtKVPart{}, FormData: []ExtFormPart{}, Options: map[string]any{}}, `{}`},
		{"mode-and-raw", ExtBody{Mode: "raw", Raw: "x"}, `{"mode":"raw","raw":"x"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := c.in.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(data) != c.want {
				t.Errorf("got %s, want %s", data, c.want)
			}
		})
	}
}

func TestCodec_LargeInputs(t *testing.T) {
	const n = 2000
	var sb strings.Builder
	sb.WriteString(`{"mode":"urlencoded","urlencoded":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"key":"k","value":"` + strings.Repeat("v", 64) + `"}`)
	}
	sb.WriteString(`]}`)

	var b ExtBody
	if err := b.UnmarshalJSON([]byte(sb.String())); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(b.URLEncoded) != n {
		t.Fatalf("len(URLEncoded) = %d, want %d", len(b.URLEncoded), n)
	}
	data, err := b.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var back ExtBody
	if err := back.UnmarshalJSON(data); err != nil {
		t.Fatalf("re-UnmarshalJSON: %v", err)
	}
	if !reflect.DeepEqual(back, b) {
		t.Error("large body round-trip mismatch")
	}

	big := strings.Repeat("x", 1<<20)
	one := ExtBody{Raw: big}
	oneData, err := one.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var oneBack ExtBody
	if err := oneBack.UnmarshalJSON(oneData); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if oneBack.Raw != big {
		t.Errorf("large raw body corrupted: len %d, want %d", len(oneBack.Raw), len(big))
	}
}

func TestExtBody_EachOptionalFieldAlone(t *testing.T) {
	cases := []struct {
		name string
		in   ExtBody
		want string
	}{
		{"options", ExtBody{Options: map[string]any{"language": "json"}}, `{"options":{"language":"json"}}`},
		{"file-and-disabled", ExtBody{File: &ExtBodyFile{Content: "c"}, Disabled: true}, `{"file":{"content":"c"},"disabled":true}`},
		{"formdata-and-options", ExtBody{FormData: []ExtFormPart{{Key: "a"}}, Options: map[string]any{"n": float64(1)}}, `{"formdata":[{"key":"a"}],"options":{"n":1}}`},
		{"urlencoded-and-file", ExtBody{URLEncoded: []ExtKVPart{{Key: "a", Value: "b"}}, File: &ExtBodyFile{Src: "s"}}, `{"urlencoded":[{"key":"a","value":"b"}],"file":{"src":"s"}}`},
		{"raw-and-disabled", ExtBody{Raw: "r", Disabled: true}, `{"raw":"r","disabled":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := c.in.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(data) != c.want {
				t.Errorf("got %s, want %s", data, c.want)
			}
			var back ExtBody
			if err := back.UnmarshalJSON(data); err != nil {
				t.Fatalf("UnmarshalJSON: %v", err)
			}
			if !reflect.DeepEqual(back, c.in) {
				t.Errorf("round-trip mismatch\n got  %+v\n want %+v", back, c.in)
			}
		})
	}
}

func TestExtFormPart_EachOptionalFieldAlone(t *testing.T) {
	cases := []struct {
		in   ExtFormPart
		want string
	}{
		{ExtFormPart{Src: "s"}, `{"key":"","src":"s"}`},
		{ExtFormPart{Type: "text"}, `{"key":"","type":"text"}`},
		{ExtFormPart{Value: "v"}, `{"key":"","value":"v"}`},
		{ExtFormPart{Disabled: true}, `{"key":"","disabled":true}`},
		{ExtFormPart{Src: "s", Disabled: true}, `{"key":"","src":"s","disabled":true}`},
	}
	for _, c := range cases {
		data, err := c.in.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if string(data) != c.want {
			t.Errorf("%+v marshalled to %s, want %s", c.in, data, c.want)
		}
	}
}

func TestExtRequest_MarshalShapes(t *testing.T) {
	cases := []struct {
		name string
		in   ExtRequest
		want string
	}{
		{"zero", ExtRequest{}, `{"method":"","url":null,"header":null,"body":{}}`},
		{"map-url", ExtRequest{Method: "GET", URL: map[string]any{"raw": "u"}}, `{"method":"GET","url":{"raw":"u"},"header":null,"body":{}}`},
		{"raw-message-url", ExtRequest{URL: json.RawMessage(`{"raw":"u"}`)}, `{"method":"","url":{"raw":"u"},"header":null,"body":{}}`},
		{"header-slice", ExtRequest{Header: []string{"a"}}, `{"method":"","url":null,"header":["a"],"body":{}}`},
		{"raw-message-header", ExtRequest{Header: json.RawMessage(`[{"key":"A"}]`)}, `{"method":"","url":null,"header":[{"key":"A"}],"body":{}}`},
		{"with-body", ExtRequest{Body: ExtBody{Mode: "raw", Raw: "x"}}, `{"method":"","url":null,"header":null,"body":{"mode":"raw","raw":"x"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := c.in.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(data) != c.want {
				t.Errorf("got %s, want %s", data, c.want)
			}
		})
	}
}

func TestExtCollection_MarshalShapes(t *testing.T) {
	cases := []struct {
		name string
		in   ExtCollection
		want string
	}{
		{"empty-item-slice", ExtCollection{Item: []ExtItem{}}, `{"info":{"name":""},"item":[]}`},
		{"named", ExtCollection{Info: ExtCollectionInfo{Name: "C"}}, `{"info":{"name":"C"},"item":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := c.in.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(data) != c.want {
				t.Errorf("got %s, want %s", data, c.want)
			}
		})
	}
}

func TestExtItem_MarshalShapes(t *testing.T) {
	cases := []struct {
		name string
		in   ExtItem
		want string
	}{
		{"empty-children", ExtItem{Name: "n", Item: []ExtItem{}}, `{"name":"n","item":[],"request":null}`},
		{"two-children", ExtItem{Item: []ExtItem{{Name: "a"}, {Name: "b"}}}, `{"name":"","item":[{"name":"a","item":null,"request":null},{"name":"b","item":null,"request":null}],"request":null}`},
		{"raw-request", ExtItem{Request: json.RawMessage(`{"method":"GET"}`)}, `{"name":"","item":null,"request":{"method":"GET"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := c.in.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(data) != c.want {
				t.Errorf("got %s, want %s", data, c.want)
			}
		})
	}
}

func TestExtBody_OmitemptyMode(t *testing.T) {
	b := ExtBody{Mode: "raw", Raw: "hello"}
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var roundtrip ExtBody
	if err := json.Unmarshal(data, &roundtrip); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if roundtrip.Mode != "raw" || roundtrip.Raw != "hello" {
		t.Errorf("round-trip lost fields: %+v", roundtrip)
	}
}

func TestExtCollection_Unmarshal(t *testing.T) {
	src := `{
		"info": {"name": "My Coll"},
		"item": [
			{"name": "req1", "request": {"method": "GET", "url": "https://example.com"}},
			{"name": "folder", "item": [
				{"name": "nested", "request": {"method": "POST"}}
			]}
		]
	}`
	var c ExtCollection
	if err := json.Unmarshal([]byte(src), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if c.Info.Name != "My Coll" {
		t.Errorf("Info.Name = %q", c.Info.Name)
	}
	if len(c.Item) != 2 {
		t.Fatalf("len Item = %d", len(c.Item))
	}
	if c.Item[0].Name != "req1" || len(c.Item[0].Request) == 0 {
		t.Errorf("first item wrong: %+v", c.Item[0])
	}
	if len(c.Item[1].Item) != 1 || c.Item[1].Item[0].Name != "nested" {
		t.Errorf("nested item missing: %+v", c.Item[1])
	}
}

func TestParsedRequest_ZeroValue(t *testing.T) {
	var r ParsedRequest
	if r.Headers != nil || r.FormParts != nil || r.URLEncoded != nil {
		t.Error("ParsedRequest zero value should have nil slices/maps")
	}
	if r.BodyType != BodyNone {
		t.Errorf("zero BodyType should be BodyNone, got %d", r.BodyType)
	}
}

func TestExtBodyPartsKeepContentTypeAndDescription(t *testing.T) {
	src := `{"mode":"formdata","formdata":[{"key":"meta","value":"v","type":"text","contentType":"application/json","description":{"content":"d","type":"text/plain"}}],"urlencoded":[{"key":"a","value":"1","description":"first"},{"key":"b","value":"2","description":null}]}`
	var b ExtBody
	if err := b.UnmarshalJSON([]byte(src)); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(b.FormData) != 1 || string(b.FormData[0].ContentType) != `"application/json"` || string(b.FormData[0].Description) != `{"content":"d","type":"text/plain"}` {
		t.Errorf("FormData = %+v", b.FormData)
	}
	if len(b.URLEncoded) != 2 || string(b.URLEncoded[0].Description) != `"first"` {
		t.Errorf("URLEncoded = %+v", b.URLEncoded)
	}
	out, err := b.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var again ExtBody
	if err := again.UnmarshalJSON(out); err != nil {
		t.Fatalf("re-unmarshal %s: %v", out, err)
	}
	if string(again.FormData[0].ContentType) != `"application/json"` || string(again.URLEncoded[0].Description) != `"first"` {
		t.Errorf("round trip lost part metadata: %s", out)
	}
}

func TestExtBodyPartsTolerateOddMetadataShapes(t *testing.T) {
	src := `{"formdata":[{"key":"k","value":"v","contentType":7,"description":[1,2]}],"urlencoded":[{"key":"a","value":"1","description":42}]}`
	var b ExtBody
	if err := b.UnmarshalJSON([]byte(src)); err != nil {
		t.Fatalf("odd metadata must not break the whole body: %v", err)
	}
	if len(b.FormData) != 1 || b.FormData[0].Key != "k" || len(b.URLEncoded) != 1 || b.URLEncoded[0].Key != "a" {
		t.Errorf("parts lost: %+v", b)
	}
}
