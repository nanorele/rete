package har

import (
	"errors"
	"testing"

	"rete/pkg/har"
)

const apiHAR = `{"log":{"version":"1.2","creator":{"name":"stub","version":"1"},
"pages":[{"id":"p1","title":"one"},{"id":"p2","title":"two"}],
"entries":[
{"pageref":"p1","request":{"method":"GET","url":"https://example.invalid/a"},"response":{"status":200,"content":{"mimeType":"text/plain","text":"aaa"}}},
{"pageref":"p2","request":{"method":"POST","url":"https://example.invalid/b"},"response":{"status":404,"content":{"mimeType":"application/json","text":"{}"}}},
{"pageref":"p2","request":{"method":"GET","url":"https://example.invalid/c"},"response":{"status":200,"content":{"mimeType":"text/plain","text":"ccc"}}}
]}}`

func loadedSection(t *testing.T) *Section {
	t.Helper()
	st := &Section{}
	if err := st.Load([]byte(apiHAR), "stub.har"); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestAPILoadAndClear(t *testing.T) {
	st := &Section{}
	if err := st.Load([]byte("nope"), "x"); !errors.Is(err, ErrNotAHARInput) {
		t.Fatalf("invalid input: %v", err)
	}
	if st.Doc != nil {
		t.Fatal("a failed load keeps the section empty")
	}
	st = loadedSection(t)
	if st.Source != "stub.har" || len(st.Doc.Entries) != 3 || st.SelReq != 0 || len(st.Resources) == 0 {
		t.Fatalf("loaded: source=%q entries=%d sel=%d files=%d", st.Source, len(st.Doc.Entries), st.SelReq, len(st.Resources))
	}
	if st.PageRequests("p2") != 2 {
		t.Errorf("page count = %d", st.PageRequests("p2"))
	}
	st.Clear()
	if st.Doc != nil || st.SelReq != -1 || st.Source != "" {
		t.Error("Clear resets the section")
	}
	if err := st.SelectPage("p1"); !errors.Is(err, ErrNoDocument) {
		t.Errorf("select on empty = %v", err)
	}
}

func TestAPISelect(t *testing.T) {
	st := loadedSection(t)
	if err := st.SelectPage("p2"); err != nil {
		t.Fatal(err)
	}
	if got := st.VisibleEntries(); len(got) != 2 || got[0] != 1 || st.SelReq != 1 {
		t.Fatalf("page p2: visible=%v sel=%d", got, st.SelReq)
	}
	if err := st.SelectPage("nope"); !errors.Is(err, ErrNoSuchPage) {
		t.Errorf("unknown page = %v", err)
	}
	if err := st.SelectEntry(0); err != nil || st.SelReq != 0 || st.SelPageID != "" {
		t.Errorf("selecting a hidden entry clears the page filter: err=%v sel=%d page=%q", err, st.SelReq, st.SelPageID)
	}
	st.SetFilter("example")
	if err := st.SelectEntry(2); err != nil || st.Filter() != "example" || st.ReqList.Position.First != 2 {
		t.Errorf("visible entry keeps the filter: err=%v filter=%q first=%d", err, st.Filter(), st.ReqList.Position.First)
	}
	if err := st.SelectEntry(9); !errors.Is(err, ErrEntryRange) {
		t.Errorf("range = %v", err)
	}
	if err := st.SelectFile(len(st.Resources) - 1); err != nil || st.TopTab != TabFiles {
		t.Errorf("select file: %v tab=%d", err, st.TopTab)
	}
	if err := st.SelectFile(-1); !errors.Is(err, ErrFileRange) {
		t.Errorf("file range = %v", err)
	}
	if err := st.SetView("info"); err != nil || st.ViewName() != "info" {
		t.Errorf("view = %v %s", err, st.ViewName())
	}
	if err := st.SetView("bogus"); !errors.Is(err, ErrUnknownView) {
		t.Errorf("bad view = %v", err)
	}
	st.TopTab = 99
	if st.ViewName() != "requests" {
		t.Error("out of range view falls back to requests")
	}
	st.SetInspectResponse(true)
	if st.InspTab != 1 {
		t.Error("inspect response")
	}
	st.SetInspectResponse(false)
	if st.InspTab != 0 {
		t.Error("inspect request")
	}
}

func TestAPIEntryMatchesAndBaseName(t *testing.T) {
	e := &har.Entry{Request: har.Request{Method: "POST", URL: "https://example.invalid/Path"}, Response: har.Response{Status: 404}}
	for text, want := range map[string]bool{"": true, " path ": true, "post": true, "404": true, "zzz": false} {
		if EntryMatches(e, text) != want {
			t.Errorf("EntryMatches(%q) != %v", text, want)
		}
	}
	if BaseName(`C:\dir\file.har`) != "file.har" || BaseName("a/b.har") != "b.har" {
		t.Error("BaseName")
	}
}
