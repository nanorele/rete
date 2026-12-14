package netlog

import (
	"testing"

	"rete/pkg/har"
)

func TestRecorderAmendReachesAnEntryAfterItsKeyMovedOn(t *testing.T) {
	log := New("")
	r := NewRecorder(log)
	if r.Ref("k") != 0 {
		t.Fatal("an unknown key has a record")
	}
	r.Begin("k", har.Entry{Request: har.Request{Method: "GET", URL: "https://example.com/first"}})
	first := r.Ref("k")
	if first == 0 {
		t.Fatal("a begun request has no record")
	}
	r.End("k", nil)
	r.Begin("k", har.Entry{Request: har.Request{Method: "GET", URL: "https://example.com/second"}})
	if second := r.Ref("k"); second == 0 || second == first {
		t.Fatalf("the next request under the same key got record %d, the first had %d", second, first)
	}
	r.Amend(first, func(e *har.Entry) { e.Response.StatusText = "late" })
	r.Begin("skipped", har.Entry{Request: har.Request{URL: "data:text/plain,x"}})
	if r.Ref("skipped") != 0 {
		t.Fatal("a request that is not recorded has a record")
	}
	es := log.Snapshot().Entries
	if len(es) != 2 || es[0].Response.StatusText != "late" || es[1].Response.StatusText != "" {
		t.Fatalf("entries after a late amendment = %+v", es)
	}
}
