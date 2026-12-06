package browser

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rete/internal/har"
)

func entryFor(url string) har.Entry {
	return har.Entry{Request: har.Request{Method: "GET", URL: url}}
}

func TestNetLogSyncMirrorsAppendsAndUpdates(t *testing.T) {
	l := NewNetLog("")
	var v LogView
	if !l.Sync(&v) || !v.Reset || v.Shift != -1 || len(v.Doc.Entries) != 0 {
		t.Fatalf("first sync = reset %v shift %d entries %d", v.Reset, v.Shift, len(v.Doc.Entries))
	}
	if l.Sync(&v) {
		t.Fatalf("sync without changes reported a change")
	}
	a := l.Add(entryFor("https://a.example/"))
	b := l.Add(entryFor("https://b.example/"))
	if !l.Sync(&v) || v.Reset || v.Appended != 2 || len(v.Changed) != 0 || len(v.Doc.Entries) != 2 {
		t.Fatalf("append sync = %+v", v)
	}
	doc := v.Doc
	l.Update(a, func(e *har.Entry) { e.Response.Status = 200 })
	c := l.Add(entryFor("https://c.example/"))
	if !l.Sync(&v) || v.Reset || v.Appended != 1 || len(v.Changed) != 1 || v.Changed[0] != 0 {
		t.Fatalf("update sync = %+v", v)
	}
	if v.Doc != doc {
		t.Fatalf("the document was replaced by an incremental sync")
	}
	if v.Doc.Entries[0].Response.Status != 200 || v.Doc.Entries[2].Request.URL != "https://c.example/" {
		t.Fatalf("mirror = %+v", v.Doc.Entries)
	}
	// An update to an entry the mirror has not seen yet is part of the append.
	d := l.Add(entryFor("https://d.example/"))
	l.Update(d, func(e *har.Entry) { e.Response.Status = 404 })
	if !l.Sync(&v) || v.Appended != 1 || len(v.Changed) != 0 || v.Doc.Entries[3].Response.Status != 404 {
		t.Fatalf("append+update sync = %+v", v)
	}
	l.Update(999, func(e *har.Entry) { t.Errorf("updated an unknown entry") })
	_, _ = b, c
}

func TestNetLogClearIsTheOnlyThingThatEmptiesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p", "requests.jsonl")
	l := NewNetLog(path)
	changes := 0
	l.OnChange(func() { changes++ })
	for i := 0; i < 3; i++ {
		id := l.Add(entryFor("https://example.com/" + strconv.Itoa(i)))
		l.Update(id, func(e *har.Entry) {
			e.Response.Status = 200
			e.Response.Content.Text = "body " + strconv.Itoa(i)
		})
		l.Finish(id)
		l.Finish(id)
	}
	pending := l.Add(entryFor("https://example.com/pending"))
	if changes == 0 {
		t.Errorf("OnChange never fired")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n != 3 {
		t.Fatalf("journal has %d lines, want 3: finishing twice must not duplicate, unfinished entries wait", n)
	}
	l.Close()

	// A restart sees everything, including the request that was in flight.
	re := NewNetLog(path)
	re.Load()
	if re.Len() != 4 {
		t.Fatalf("reloaded %d entries, want 4", re.Len())
	}
	es := re.Snapshot().Entries
	if es[1].Response.Content.Text != "body 1" || es[3].Request.URL != "https://example.com/pending" {
		t.Fatalf("reloaded entries = %+v", es)
	}
	var v LogView
	re.Sync(&v)
	re.Clear()
	if !re.Sync(&v) || !v.Reset || v.Shift != -1 || len(v.Doc.Entries) != 0 {
		t.Fatalf("sync after clear = %+v", v)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("journal file survived Clear: %v", err)
	}
	re.Update(pending, func(e *har.Entry) { t.Errorf("an entry survived Clear") })
	re.Close()
	again := NewNetLog(path)
	again.Load()
	if again.Len() != 0 {
		t.Fatalf("%d entries came back after Clear", again.Len())
	}
}

func TestNetLogLoadKeepsEntriesRecordedMeanwhile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	old := NewNetLog(path)
	old.Finish(old.Add(entryFor("https://example.com/old")))
	old.Close()

	l := NewNetLog(path)
	live := l.Add(entryFor("https://example.com/live"))
	l.Load()
	es := l.Snapshot().Entries
	if len(es) != 2 || es[0].Request.URL != "https://example.com/old" || es[1].Request.URL != "https://example.com/live" {
		t.Fatalf("entries = %+v", es)
	}
	l.Update(live, func(e *har.Entry) { e.Response.Status = 204 })
	if l.Snapshot().Entries[1].Response.Status != 204 {
		t.Fatalf("the handle of a live entry broke across Load")
	}
	l.Load()
	if l.Len() != 2 {
		t.Fatalf("a second Load duplicated the journal: %d", l.Len())
	}
	l.Close()
}

func TestNetLogSkipsBrokenJournalLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	good, _ := har.MarshalEntry(&har.Entry{Request: har.Request{Method: "GET", URL: "https://example.com/ok"}})
	if err := os.WriteFile(path, []byte("{broken\n\n"+string(good)+"\n{\"request\":"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := NewNetLog(path)
	l.Load()
	if l.Len() != 1 || l.Snapshot().Entries[0].Request.URL != "https://example.com/ok" {
		t.Fatalf("entries = %+v", l.Snapshot().Entries)
	}
	l.Close()
}

func TestNetLogTrimsOldestAndReportsTheShift(t *testing.T) {
	l := NewNetLog("")
	var v LogView
	first := l.Add(entryFor("https://example.com/0"))
	for i := 1; i < MaxLogEntries+logTrimChunk; i++ {
		l.Add(entryFor("https://example.com/" + strconv.Itoa(i)))
	}
	l.Sync(&v)
	if len(v.Doc.Entries) != MaxLogEntries+logTrimChunk {
		t.Fatalf("mirror has %d entries", len(v.Doc.Entries))
	}
	last := l.Add(entryFor("https://example.com/last"))
	if l.Len() != MaxLogEntries {
		t.Fatalf("journal has %d entries after trimming, want %d", l.Len(), MaxLogEntries)
	}
	if !l.Sync(&v) || !v.Reset || v.Shift != logTrimChunk+1 {
		t.Fatalf("sync after trim: reset %v shift %d, want shift %d", v.Reset, v.Shift, logTrimChunk+1)
	}
	if got := v.Doc.Entries[0].Request.URL; got != "https://example.com/"+strconv.Itoa(logTrimChunk+1) {
		t.Fatalf("oldest kept entry = %s", got)
	}
	l.Update(first, func(e *har.Entry) { t.Errorf("a trimmed entry was updated") })
	l.Update(last, func(e *har.Entry) { e.Response.Status = 200 })
	if !l.Sync(&v) || v.Reset || len(v.Changed) != 1 || v.Changed[0] != MaxLogEntries-1 {
		t.Fatalf("handles broke after trimming: %+v", v.Changed)
	}
}

func TestNetLogPausedRecordingDropsNewRequests(t *testing.T) {
	l := NewNetLog("")
	l.SetRecording(false)
	if l.Recording() {
		t.Fatal("still recording")
	}
	if id := l.Add(entryFor("https://example.com/")); id != 0 || l.Len() != 0 {
		t.Fatalf("a request was journaled while paused (id %d)", id)
	}
	l.Finish(0)
	l.SetRecording(true)
	if id := l.Add(entryFor("https://example.com/")); id == 0 || l.Len() != 1 {
		t.Fatalf("recording did not resume")
	}
}

func TestNetLogBodyBudgetStripsOldestBodies(t *testing.T) {
	l := NewNetLog("")
	body := strings.Repeat("x", MaxBodyBytes)
	n := logBodyBudget/MaxBodyBytes + 3
	ids := make([]uint64, n)
	for i := range ids {
		ids[i] = l.Add(entryFor("https://example.com/" + strconv.Itoa(i)))
		l.Update(ids[i], func(e *har.Entry) { e.Response.Content.Text = body })
	}
	es := l.Snapshot().Entries
	if es[0].Response.Content.Text != "" {
		t.Fatalf("the oldest body was kept past the budget")
	}
	if es[n-1].Response.Content.Text == "" {
		t.Fatalf("the newest body was dropped")
	}
	var total int64
	for i := range es {
		total += entryBodySize(&es[i])
	}
	if total > logBodyBudget {
		t.Fatalf("bodies hold %d bytes, budget is %d", total, logBodyBudget)
	}
	if es[0].Request.URL != "https://example.com/0" {
		t.Fatalf("stripping a body must keep the request itself")
	}
}
