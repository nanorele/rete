package workspace

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"rete/internal/model"
)

func TestResolveTemplate(t *testing.T) {
	out, missing := ResolveTemplate("{{a}}/{{ b }}/{{a}}/{{c}}/{{c}}", map[string]string{"a": "x"})
	if out != "x/{{ b }}/x/{{c}}/{{c}}" || !reflect.DeepEqual(missing, []string{"b", "c"}) {
		t.Errorf("ResolveTemplate = %q %v", out, missing)
	}
	if out, missing := ResolveTemplate("plain", nil); out != "plain" || missing != nil {
		t.Errorf("plain = %q %v", out, missing)
	}
	if out, missing := ResolveTemplate("{{$guid}}", nil); len(out) != 36 || missing != nil {
		t.Errorf("dynamic = %q %v", out, missing)
	}
}

func TestShowExampleAndResponse(t *testing.T) {
	th := errTabTheme()
	tab := NewRequestTab("t")
	tab.URLInput.SetText("https://example.invalid/base")
	tab.Examples = []model.ParsedExample{{Name: "ok", Method: "POST", URL: "https://example.invalid/ex", Code: 201, Status: "Created", RespBody: `{"id":1}`}}
	if err := tab.ShowExample(th, 1); !errors.Is(err, ErrExampleRange) {
		t.Fatalf("range = %v", err)
	}
	if err := tab.ShowExample(th, -2); !errors.Is(err, ErrExampleRange) {
		t.Fatalf("range low = %v", err)
	}
	if err := tab.ShowExample(th, 0); err != nil || tab.ExampleSel != 0 || tab.URLInput.Text() != "https://example.invalid/ex" || tab.RespEditor.Text() != `{"id":1}` {
		t.Fatalf("show = %v sel=%d url=%q", err, tab.ExampleSel, tab.URLInput.Text())
	}
	if r := tab.Response(); r.Size != 8 || !r.JSON {
		t.Errorf("response = %+v", r)
	}
	if err := tab.ShowExample(th, -1); err != nil || tab.ExampleSel != -1 || tab.URLInput.Text() != "https://example.invalid/base" {
		t.Errorf("back = %v url=%q", err, tab.URLInput.Text())
	}
	tab.LastTimings = Timings{TTFB: time.Millisecond}
	if tab.Response().Timings.TTFB != time.Millisecond {
		t.Error("timings")
	}
}
