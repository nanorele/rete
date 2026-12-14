package netlog

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rete/pkg/har"
)

func entryFor(url string) har.Entry {
	return har.Entry{Request: har.Request{Method: "GET", URL: url}}
}

func TestNetLogSyncMirrorsAppendsAndUpdates(t *testing.T) {
	l := New("")
	var v View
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
	l := New(path)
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

	re := New(path)
	re.Load()
	if re.Len() != 4 {
		t.Fatalf("reloaded %d entries, want 4", re.Len())
	}
	es := re.Snapshot().Entries
	if es[1].Response.Content.Text != "body 1" || es[3].Request.URL != "https://example.com/pending" {
		t.Fatalf("reloaded entries = %+v", es)
	}
	var v View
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
	again := New(path)
	again.Load()
	if again.Len() != 0 {
		t.Fatalf("%d entries came back after Clear", again.Len())
	}
}

func TestNetLogLoadKeepsEntriesRecordedMeanwhile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	old := New(path)
	old.Finish(old.Add(entryFor("https://example.com/old")))
	old.Close()

	l := New(path)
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
	l := New(path)
	l.Load()
	if l.Len() != 1 || l.Snapshot().Entries[0].Request.URL != "https://example.com/ok" {
		t.Fatalf("entries = %+v", l.Snapshot().Entries)
	}
	l.Close()
}

func TestNetLogTrimsOldestAndReportsTheShift(t *testing.T) {
	l := New("")
	var v View
	first := l.Add(entryFor("https://example.com/0"))
	for i := 1; i < MaxEntries+logTrimChunk; i++ {
		l.Add(entryFor("https://example.com/" + strconv.Itoa(i)))
	}
	l.Sync(&v)
	if len(v.Doc.Entries) != MaxEntries+logTrimChunk {
		t.Fatalf("mirror has %d entries", len(v.Doc.Entries))
	}
	last := l.Add(entryFor("https://example.com/last"))
	if l.Len() != MaxEntries {
		t.Fatalf("journal has %d entries after trimming, want %d", l.Len(), MaxEntries)
	}
	if !l.Sync(&v) || !v.Reset || v.Shift != logTrimChunk+1 {
		t.Fatalf("sync after trim: reset %v shift %d, want shift %d", v.Reset, v.Shift, logTrimChunk+1)
	}
	if got := v.Doc.Entries[0].Request.URL; got != "https://example.com/"+strconv.Itoa(logTrimChunk+1) {
		t.Fatalf("oldest kept entry = %s", got)
	}
	l.Update(first, func(e *har.Entry) { t.Errorf("a trimmed entry was updated") })
	l.Update(last, func(e *har.Entry) { e.Response.Status = 200 })
	if !l.Sync(&v) || v.Reset || len(v.Changed) != 1 || v.Changed[0] != MaxEntries-1 {
		t.Fatalf("handles broke after trimming: %+v", v.Changed)
	}
}

func TestNetLogPausedRecordingDropsNewRequests(t *testing.T) {
	l := New("")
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
	l := New("")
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

func journalLine(t *testing.T, url, body string) []byte {
	t.Helper()
	e := entryFor(url)
	e.Response.Content.Text = body
	line, err := har.MarshalEntry(&e)
	if err != nil {
		t.Fatal(err)
	}
	return append(line, '\n')
}

func journalURLs(l *Log) []string {
	var urls []string
	for _, e := range l.Snapshot().Entries {
		urls = append(urls, e.Request.URL)
	}
	return urls
}

func TestJournalEntriesAfterAnOverlongLineAreStillLoaded(t *testing.T) {
	old := journalMaxLen
	journalMaxLen = 4 << 10
	t.Cleanup(func() { journalMaxLen = old })

	path := filepath.Join(t.TempDir(), "requests.jsonl")
	var file []byte
	file = append(file, journalLine(t, "https://a.example/", "")...)
	file = append(file, journalLine(t, "https://huge.example/", strings.Repeat("x", 32*journalMaxLen))...)
	file = append(file, journalLine(t, "https://b.example/", "")...)
	file = append(file, journalLine(t, "https://c.example/", "")...)
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	l := New(path)
	l.Load()
	t.Cleanup(l.Close)
	got := strings.Join(journalURLs(l), " ")
	if want := "https://a.example/ https://b.example/ https://c.example/"; got != want {
		t.Fatalf("loaded %q, want %q: one record over the line limit must not hide the records after it", got, want)
	}
}

func TestJournalWithATornLastLineKeepsTheNextEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	torn := append(journalLine(t, "https://whole.example/", ""), []byte(`{"startedDateTime":"","request":{"method":"GET","url":"https://torn.exa`)...)
	if err := os.WriteFile(path, torn, 0o600); err != nil {
		t.Fatal(err)
	}
	l := New(path)
	l.Finish(l.Add(entryFor("https://next.example/")))
	l.Close()

	again := New(path)
	again.Load()
	t.Cleanup(again.Close)
	got := strings.Join(journalURLs(again), " ")
	if want := "https://whole.example/ https://next.example/"; got != want {
		t.Fatalf("loaded %q, want %q: a record cut off by a crash must not swallow the one written after it", got, want)
	}
}

func TestSnapshotDeclaresThePagesItsEntriesReferTo(t *testing.T) {
	l := New("")
	for _, e := range []har.Entry{
		{PageRef: "TAB-1", StartedDateTime: "2026-12-06T10:00:00Z", Request: har.Request{Method: "GET", URL: "https://one.example/"}},
		{PageRef: "TAB-1", StartedDateTime: "2026-12-06T10:00:01Z", Request: har.Request{Method: "GET", URL: "https://one.example/app.js"}},
		{StartedDateTime: "2026-12-06T10:00:02Z", Request: har.Request{Method: "GET", URL: "https://worker.example/"}},
		{PageRef: "TAB-2", StartedDateTime: "2026-12-06T10:00:03Z", Request: har.Request{Method: "GET", URL: "https://two.example/"}},
	} {
		l.Add(e)
	}
	data, err := har.Marshal(l.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := har.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]har.Page{}
	for _, p := range doc.Pages {
		if _, dup := pages[p.ID]; dup {
			t.Errorf("page %q is declared twice", p.ID)
		}
		pages[p.ID] = p
	}
	for _, e := range doc.Entries {
		if e.PageRef == "" {
			continue
		}
		if _, ok := pages[e.PageRef]; !ok {
			t.Errorf("%s refers to page %q, which the exported document does not declare", e.Request.URL, e.PageRef)
		}
	}
	if len(doc.Pages) != 2 {
		t.Fatalf("pages = %+v, want the two tabs", doc.Pages)
	}
	if p := doc.Pages[0]; p.ID != "TAB-1" || p.StartedDateTime != "2026-12-06T10:00:00Z" || p.Title != "https://one.example/" {
		t.Errorf("first page = %+v", p)
	}
}

func TestReadJournalLines(t *testing.T) {
	long := strings.Repeat("L", 200<<10)
	in := "one\n\r\n  two  \r\n" + long + "\nthree\n" + strings.Repeat("M", 90) + "\nlast"
	var got []string
	readJournal(strings.NewReader(in), 64, func(line []byte) { got = append(got, string(line)) })
	if want := "one|two|three|last"; strings.Join(got, "|") != want {
		t.Fatalf("lines = %q, want %q", strings.Join(got, "|"), want)
	}
	got = nil
	readJournal(strings.NewReader(in), 1<<20, func(line []byte) { got = append(got, string(line)) })
	if len(got) != 6 || got[2] != long || len(got[4]) != 90 {
		t.Fatalf("with room for every line %d lines came back", len(got))
	}
	readJournal(strings.NewReader(""), 64, func([]byte) { t.Errorf("an empty journal produced a line") })
}

func TestJournalLoadStaysWithinTheBodyBudget(t *testing.T) {
	var file strings.Builder
	body := strings.Repeat("b", 1000)
	for i := 0; i < 40; i++ {
		file.Write(journalLine(t, "https://example.com/"+strconv.Itoa(i), body))
	}
	file.WriteString("{broken\n")
	loaded, total := loadJournal(strings.NewReader(file.String()), 1<<20, 10_500)
	if total != 40 || len(loaded) != 40 {
		t.Fatalf("loaded %d of %d records, want 40 of 40", len(loaded), total)
	}
	var kept int64
	for i := range loaded {
		kept += entryBodySize(&loaded[i])
		if loaded[i].Request.URL != "https://example.com/"+strconv.Itoa(i) {
			t.Fatalf("record %d is %s", i, loaded[i].Request.URL)
		}
	}
	if kept > 10_500 || kept < 10_000 {
		t.Fatalf("the loaded records hold %d body bytes, the budget is 10500", kept)
	}
	if loaded[0].Response.Content.Text != "" || loaded[39].Response.Content.Text != body {
		t.Fatalf("the budget must take bodies from the oldest records and leave the newest")
	}
}

type readHook struct {
	io.ReadCloser
	before func()
}

func (r *readHook) Read(p []byte) (int, error) {
	if r.before != nil {
		r.before()
		r.before = nil
	}
	return r.ReadCloser.Read(p)
}

func TestJournalClearedWhileItLoadsStaysEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	var file []byte
	for _, u := range []string{"https://a.example/", "https://b.example/", "https://c.example/"} {
		file = append(file, journalLine(t, u, "")...)
	}
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	l := New(path)
	old := openJournal
	openJournal = func(path string) (io.ReadCloser, error) {
		f, err := old(path)
		if err != nil {
			return nil, err
		}
		return &readHook{ReadCloser: f, before: l.Clear}, nil
	}
	t.Cleanup(func() { openJournal = old })
	l.Load()
	if got := journalURLs(l); len(got) != 0 {
		t.Fatalf("the journal was cleared while it was being read, and afterwards holds %q", got)
	}
	kept := l.Add(entryFor("https://after.example/"))
	l.Finish(kept)
	l.Close()

	openJournal = old
	again := New(path)
	again.Load()
	t.Cleanup(again.Close)
	if got := strings.Join(journalURLs(again), " "); got != "https://after.example/" {
		t.Fatalf("after a restart the cleared journal holds %q, want only what was recorded after it was cleared", got)
	}
}

func TestJournalRecordWrittenWhileItLoadsIsNotLoadedTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.jsonl")
	if err := os.WriteFile(path, journalLine(t, "https://old.example/", ""), 0o600); err != nil {
		t.Fatal(err)
	}
	l := New(path)
	old := openJournal
	openJournal = func(path string) (io.ReadCloser, error) {
		f, err := old(path)
		if err != nil {
			return nil, err
		}
		return &readHook{ReadCloser: f, before: func() { l.Finish(l.Add(entryFor("https://live.example/"))) }}, nil
	}
	t.Cleanup(func() { openJournal = old })
	l.Load()
	t.Cleanup(l.Close)
	if got := strings.Join(journalURLs(l), " "); got != "https://old.example/ https://live.example/" {
		t.Fatalf("journal = %q: a request that finished while the file was being read must appear once", got)
	}
}
