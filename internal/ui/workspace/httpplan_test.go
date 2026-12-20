package workspace

import (
	"context"
	"io"
	"testing"

	"rete/internal/model"
)

func TestPrepareHTTPRequestExpandsEnvAndBody(t *testing.T) {
	tab := NewRequestTab("t")
	tab.Method = "POST"
	tab.URLInput.SetText("{{base}}/items")
	tab.BodyType = model.BodyRaw
	tab.ReqEditor.SetText(`{"name":"{{who}}"}`)
	tab.AddHeader("X-Test", "{{who}}")
	req, cancel, err := tab.PrepareHTTPRequest(context.Background(), map[string]string{"base": "http://example.invalid", "who": "placeholder"})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if req.Method != "POST" || req.URL.String() != "http://example.invalid/items" {
		t.Errorf("req = %s %s", req.Method, req.URL)
	}
	if req.Header.Get("X-Test") != "placeholder" {
		t.Errorf("header = %q", req.Header.Get("X-Test"))
	}
	body, _ := io.ReadAll(req.Body)
	if string(body) != `{"name":"placeholder"}` {
		t.Errorf("body = %s", body)
	}
	if tab.IsRequesting() {
		t.Error("preparing must not mark the tab as requesting")
	}
}

func TestPrepareHTTPRequestRejectsEmptyURL(t *testing.T) {
	tab := NewRequestTab("t")
	if _, _, err := tab.PrepareHTTPRequest(context.Background(), nil); err == nil {
		t.Error("empty URL must fail")
	}
}
