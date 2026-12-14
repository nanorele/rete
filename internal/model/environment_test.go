package model

import (
	"encoding/json"
	"testing"
)

func TestExtEnvironment_Decode(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		check func(t *testing.T, e ExtEnvironment)
	}{
		{"full", `{"name":"Dev","highlight_color":"#f80","values":[{"key":"h","value":"l"}]}`,
			func(t *testing.T, e ExtEnvironment) {
				if e.Name != "Dev" || e.HighlightColor != "#f80" || len(e.Values) != 1 {
					t.Errorf("got %+v", e)
				}
			}},
		{"extra-postman-fields", `{"name":"D","values":[{"key":"k","value":"v","enabled":false,"type":"secret"}],"_postman_variable_scope":"environment"}`,
			func(t *testing.T, e ExtEnvironment) {
				if len(e.Values) != 1 || e.Values[0].Key != "k" || e.Values[0].Value != "v" {
					t.Errorf("got %+v", e)
				}
			}},
		{"null-values", `{"name":"D","values":null}`, func(t *testing.T, e ExtEnvironment) {
			if e.Values != nil {
				t.Errorf("Values = %#v, want nil", e.Values)
			}
		}},
		{"empty-values", `{"values":[]}`, func(t *testing.T, e ExtEnvironment) {
			if e.Values == nil || len(e.Values) != 0 {
				t.Errorf("Values = %#v, want empty non-nil", e.Values)
			}
		}},
		{"null-element", `{"values":[null,{"key":"k"}]}`, func(t *testing.T, e ExtEnvironment) {
			if len(e.Values) != 2 || e.Values[0] != (ExtEnvVar{}) || e.Values[1].Key != "k" {
				t.Errorf("Values = %#v", e.Values)
			}
		}},
		{"unicode", `{"name":"日本語","values":[{"key":"😀","value":"\t\n\"\\"}]}`,
			func(t *testing.T, e ExtEnvironment) {
				if e.Name != "日本語" {
					t.Errorf("Name = %q", e.Name)
				}
				if e.Values[0].Value != "\t\n\"\\" {
					t.Errorf("Value = %q", e.Values[0].Value)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var e ExtEnvironment
			if err := e.UnmarshalJSON([]byte(c.in)); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", c.in, err)
			}
			c.check(t, e)
		})
	}
}

func TestExtEnvVar_ConvertibleToEnvVar(t *testing.T) {
	src := ExtEnvVar{Key: "k", Value: "v"}
	got := src.EnvVar()
	if got != (EnvVar{Key: "k", Value: "v"}) {
		t.Errorf("conversion lost data: %+v", got)
	}
	back := got.Ext()
	if back != src {
		t.Errorf("round-trip conversion mismatch: %+v", back)
	}
}

func TestExtEnvVarCarriesDisabledAndType(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want EnvVar
	}{
		{"enabled-false", `{"key":"k","value":"v","enabled":false}`, EnvVar{Key: "k", Value: "v", Disabled: true}},
		{"enabled-true", `{"key":"k","value":"v","enabled":true}`, EnvVar{Key: "k", Value: "v"}},
		{"enabled-absent", `{"key":"k","value":"v"}`, EnvVar{Key: "k", Value: "v"}},
		{"enabled-null", `{"key":"k","value":"v","enabled":null}`, EnvVar{Key: "k", Value: "v"}},
		{"enabled-not-bool", `{"key":"k","value":"v","enabled":"false"}`, EnvVar{Key: "k", Value: "v"}},
		{"legacy-disabled", `{"key":"k","value":"v","disabled":true}`, EnvVar{Key: "k", Value: "v", Disabled: true}},
		{"disabled-false", `{"key":"k","value":"v","disabled":false}`, EnvVar{Key: "k", Value: "v"}},
		{"secret", `{"key":"k","value":"v","type":"secret","enabled":false}`, EnvVar{Key: "k", Value: "v", Type: "secret", Disabled: true}},
		{"type-not-string", `{"key":"k","value":"v","type":7}`, EnvVar{Key: "k", Value: "v"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ext ExtEnvVar
			if err := ext.UnmarshalJSON([]byte(c.in)); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", c.in, err)
			}
			if got := ext.EnvVar(); got != c.want {
				t.Errorf("EnvVar() = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestEnvVarExtWritesOnlyMeaningfulFlags(t *testing.T) {
	cases := []struct {
		in   EnvVar
		want string
	}{
		{EnvVar{Key: "k", Value: "v"}, `{"key":"k","value":"v"}`},
		{EnvVar{Key: "k", Value: "v", Disabled: true}, `{"key":"k","value":"v","enabled":false}`},
		{EnvVar{Key: "k", Value: "v", Type: "secret"}, `{"key":"k","value":"v","type":"secret"}`},
		{EnvVar{Key: "k", Value: "v", Type: "secret", Disabled: true}, `{"key":"k","value":"v","type":"secret","enabled":false}`},
	}
	for _, c := range cases {
		data, err := c.in.Ext().MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON(%+v): %v", c.in, err)
		}
		if string(data) != c.want {
			t.Errorf("Ext(%+v) = %s, want %s", c.in, data, c.want)
		}
		var back ExtEnvVar
		if err := back.UnmarshalJSON(data); err != nil {
			t.Fatalf("UnmarshalJSON(%s): %v", data, err)
		}
		if got := back.EnvVar(); got != c.in {
			t.Errorf("round trip of %+v gave %+v", c.in, got)
		}
	}
}

func TestExtEnvironment_HighlightColorAlone(t *testing.T) {
	e := ExtEnvironment{HighlightColor: "#abc"}
	data, err := e.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if string(data) != `{"name":"","values":null,"highlight_color":"#abc"}` {
		t.Errorf("got %s", data)
	}
}

func TestExtEnvironment_Unmarshal(t *testing.T) {
	src := `{
		"name": "Dev",
		"highlight_color": "#ff8800",
		"values": [
			{"key": "host", "value": "localhost"},
			{"key": "port", "value": "8080", "enabled": true},
			{"key": "off", "value": "x", "enabled": false}
		]
	}`
	var e ExtEnvironment
	if err := json.Unmarshal([]byte(src), &e); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if e.Name != "Dev" || e.HighlightColor != "#ff8800" {
		t.Errorf("header fields wrong: %+v", e)
	}
	if len(e.Values) != 3 {
		t.Fatalf("len Values = %d", len(e.Values))
	}
	if e.Values[0].Key != "host" || e.Values[0].Value != "localhost" {
		t.Errorf("values[0] = %+v", e.Values[0])
	}
	if e.Values[2].Key != "off" || e.Values[2].Value != "x" {
		t.Errorf("values[2] = %+v", e.Values[2])
	}
}

func TestEnvVar_JSONRoundTrip(t *testing.T) {
	v := EnvVar{Key: "k", Value: "v"}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out EnvVar
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out != v {
		t.Errorf("round-trip mismatch: %+v vs %+v", out, v)
	}
}
