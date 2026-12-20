package workspace

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"rete/internal/model"
	"rete/internal/persist"
)

func TestTabFromStateDefaults(t *testing.T) {
	rt := TabFromState(persist.TabState{})
	if rt.Title != "New request" {
		t.Errorf("Title = %q, want the placeholder", rt.Title)
	}
	if rt.Method != "GET" {
		t.Errorf("Method = %q, want GET", rt.Method)
	}
	if rt.WS != nil {
		t.Error("a state with no WS block must not create a WS session")
	}
	if rt.GQL != nil {
		t.Error("a state with no GQL block must not create a GQL session")
	}
}

func TestTabFromStateKindOverridesMethod(t *testing.T) {
	cases := []struct {
		kind   string
		method string
		want   string
	}{
		{TabKindWebSocket, "POST", MethodWS},
		{TabKindGraphQL, "GET", MethodGraphQL},
		{TabKindHTTP, "PATCH", "PATCH"},
		{TabKindHTTP, "", "GET"},
	}
	for _, c := range cases {
		rt := TabFromState(persist.TabState{Kind: c.kind, Method: c.method, Title: "x"})
		if rt.Method != c.want {
			t.Errorf("kind=%q method=%q -> %q, want %q", c.kind, c.method, rt.Method, c.want)
		}
	}
}

func TestTabFromStateIgnoresOutOfRangeRatios(t *testing.T) {
	base := NewRequestTab("x")
	rt := TabFromState(persist.TabState{
		Title: "x", SplitRatio: 0, VStackRatio: 0, HeaderSplitRatio: 0,
	})
	if rt.SplitRatio != base.SplitRatio {
		t.Errorf("SplitRatio = %v, want the default %v when the saved value is 0", rt.SplitRatio, base.SplitRatio)
	}
	if rt.VStackRatio != base.VStackRatio {
		t.Errorf("VStackRatio = %v, want the default %v", rt.VStackRatio, base.VStackRatio)
	}
	if rt.HeaderKeyW != base.HeaderKeyW {
		t.Errorf("HeaderKeyW = %v, want the default %v", rt.HeaderKeyW, base.HeaderKeyW)
	}
}

func TestStateFromTabOmitsEmptyAuth(t *testing.T) {
	src := NewRequestTab("t")
	if ts := StateFromTab(src); ts.Auth != nil {
		t.Errorf("Auth = %+v, want nil when no auth is configured", ts.Auth)
	}
	src.ApplyAuth(model.ParsedAuth{Type: "bearer", Token: "z"})
	ts := StateFromTab(src)
	if ts.Auth == nil || ts.Auth.Type != "bearer" || ts.Auth.Token != "z" {
		t.Errorf("Auth = %+v", ts.Auth)
	}
}

func TestStateFromTabGraphQLRoundTrip(t *testing.T) {
	src := NewRequestTab("GQL")
	src.Method = MethodGraphQL
	g := src.EnsureGQL()
	g.Query.SetText("{ me { id } }")
	g.Variables.SetText(`{"a":1}`)
	g.VarsSplitRatio = 0.35

	ts := StateFromTab(src)
	if ts.Kind != TabKindGraphQL || ts.GQL == nil {
		t.Fatalf("Kind = %q, GQL = %+v", ts.Kind, ts.GQL)
	}

	dst := TabFromState(ts)
	if dst.Method != MethodGraphQL {
		t.Errorf("Method = %q", dst.Method)
	}
	if dst.GQL == nil {
		t.Fatal("GQL session not restored")
	}
	if dst.GQL.Query.Text() != "{ me { id } }" {
		t.Errorf("query = %q", dst.GQL.Query.Text())
	}
	if dst.GQL.Variables.Text() != `{"a":1}` {
		t.Errorf("variables = %q", dst.GQL.Variables.Text())
	}
	if dst.GQL.VarsSplitRatio != 0.35 {
		t.Errorf("VarsSplitRatio = %v", dst.GQL.VarsSplitRatio)
	}
}

func TestTabFromStateGraphQLZeroRatioKeepsDefault(t *testing.T) {
	rt := TabFromState(persist.TabState{
		Title: "g", Kind: TabKindGraphQL,
		GQL: &persist.GQLTabState{Query: "{a}", VarsSplitRatio: 0},
	})
	if rt.GQL == nil {
		t.Fatal("GQL session missing")
	}
	if rt.GQL.VarsSplitRatio != 0.6 {
		t.Errorf("VarsSplitRatio = %v, want the 0.6 default", rt.GQL.VarsSplitRatio)
	}
}

func TestTabFromStateMissingFilesReportZeroSize(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone.bin")
	rt := TabFromState(persist.TabState{
		Title:      "t",
		BinaryPath: missing,
		FormParts:  []persist.FormPartState{{Key: "f", Kind: "file", FilePath: missing}},
	})
	if rt.BinaryFileSize != 0 {
		t.Errorf("BinaryFileSize = %d, want 0", rt.BinaryFileSize)
	}
	if len(rt.FormParts) != 1 || rt.FormParts[0].FileSize != 0 {
		t.Errorf("form part size = %#v, want 0", rt.FormParts)
	}
	if rt.BinaryFilePath != missing {
		t.Errorf("BinaryFilePath = %q, want the path kept even when the file is gone", rt.BinaryFilePath)
	}
}

func TestP4L28DeletedAutoHeaderSurvivesRestart(t *testing.T) {
	rig := newVStackRig()
	rig.tab.UpdateSystemHeaders()
	rig.frames(2)
	ua := generatedHeader(rig.tab, "User-Agent")
	if ua == nil {
		t.Fatalf("setup: no generated User-Agent row")
	}
	ua.DelBtn.Click()
	rig.frames(2)
	if generatedHeader(rig.tab, "User-Agent") != nil {
		t.Fatalf("setup: delete did not remove the row")
	}

	data, err := json.Marshal(persist.AppState{Tabs: []persist.TabState{StateFromTab(rig.tab)}})
	if err != nil {
		t.Fatal(err)
	}
	var back persist.AppState
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	got := TabFromState(back.Tabs[0])
	if generatedHeader(got, "User-Agent") != nil {
		t.Errorf("after a restart the deleted auto User-Agent row is back")
	}
	got.ReqEditor.Insert(0, " ")
	got.UpdateSystemHeaders()
	if generatedHeader(got, "User-Agent") != nil {
		t.Errorf("after a restart and a body edit the deleted auto User-Agent row is back")
	}
	if generatedHeader(got, "Content-Type") == nil {
		t.Errorf("the auto Content-Type row was not deleted and must survive the restart")
	}
	req, _, cancel, err := got.prepareRequest(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if v, ok := req.Header["User-Agent"]; !ok || len(v) != 1 || v[0] != "" {
		t.Errorf("restored tab sends User-Agent %v (present=%v), want the explicit empty value", v, ok)
	}
}

func TestTabStateKeepsPartMetadata(t *testing.T) {
	src := NewRequestTab("t")
	src.BodyType = model.BodyFormData
	src.applyFormParts([]model.ParsedFormPart{{Key: "meta", Value: "{}", ContentType: "application/json", Description: `"metadata"`}})
	src.applyURLEncoded([]model.ParsedKV{{Key: "a", Value: "1", Description: `{"content":"first"}`}})

	ts := StateFromTab(src)
	data, err := json.Marshal(ts)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	var loaded persist.TabState
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	rt := TabFromState(loaded)
	if len(rt.FormParts) != 1 || rt.FormParts[0].ContentType != "application/json" || rt.FormParts[0].Description != `"metadata"` {
		t.Errorf("form part metadata lost across a restart: %s", data)
	}
	if len(rt.URLEncoded) != 1 || rt.URLEncoded[0].Description != `{"content":"first"}` {
		t.Errorf("urlencoded description lost across a restart: %s", data)
	}
}

func TestTabStateLastActive(t *testing.T) {
	at := time.Unix(1700000000, 0)
	rt := NewRequestTab("a")
	rt.LastActive = at
	ts := StateFromTab(rt)
	if ts.LastActive != at.Unix() {
		t.Fatalf("saved last_active = %d", ts.LastActive)
	}
	if back := TabFromState(ts); !back.LastActive.Equal(at) {
		t.Errorf("restored = %v", back.LastActive)
	}
	before := time.Now().Add(-time.Second)
	if fresh := TabFromState(persist.TabState{Title: "old"}); fresh.LastActive.Before(before) {
		t.Error("a tab saved before last_active existed starts its clock at load time")
	}
	rt.LastActive = time.Time{}
	if StateFromTab(rt).LastActive != 0 || unixOrZero(time.Time{}) != 0 {
		t.Error("a zero time is not written")
	}
}
