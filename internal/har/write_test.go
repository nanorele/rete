package har

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func sampleEntries() []Entry {
	return []Entry{
		{
			StartedDateTime: "2026-12-06T10:00:00.5Z",
			Time:            123.5,
			PageRef:         "page_1",
			ServerIPAddress: "203.0.113.7",
			Request: Request{
				Method:      "POST",
				URL:         "https://api.example.com/items?page=2",
				HTTPVersion: "h2",
				Headers:     []Header{{Name: "Content-Type", Value: "application/json"}, {Name: "Cookie", Value: "a=1"}},
				QueryString: []Header{{Name: "page", Value: "2"}},
				BodySize:    7,
				PostData:    PostData{MimeType: "application/json", Text: `{"a":1}`},
			},
			Response: Response{
				Status:      201,
				StatusText:  "Created",
				HTTPVersion: "h2",
				Headers:     []Header{{Name: "Set-Cookie", Value: "x=1"}, {Name: "Set-Cookie", Value: "y=2"}},
				RedirectURL: "",
				BodySize:    180,
				Content:     Content{Size: 11, MimeType: "application/json", Text: `{"ok":true}`},
			},
		},
		{
			StartedDateTime: "2026-12-06T10:00:01Z",
			Request:         Request{Method: "GET", URL: "https://cdn.example.com/logo.png"},
			Response: Response{
				Status:  200,
				Content: Content{Size: 3, MimeType: "image/png", Text: "AAEC", Encoding: "base64"},
			},
		},
		{
			Request:  Request{Method: "GET", URL: "wss://live.example.com/socket"},
			Response: Response{Status: 101, StatusText: "Switching Protocols"},
			WebSocketMessages: []WSMessage{
				{Type: "send", Time: 1796551200.25, Opcode: 1, Data: "ping"},
				{Type: "receive", Time: 1796551200.5, Opcode: 2, Data: "AAEC"},
			},
		},
		{
			Request:  Request{Method: "GET", URL: "https://down.example.com/"},
			Response: Response{StatusText: "net::ERR_CONNECTION_REFUSED"},
		},
	}
}

func TestMarshalRoundTripsThroughParse(t *testing.T) {
	doc := &HAR{
		Creator: Creator{Name: "Rete Explorer", Version: "1"},
		Browser: Creator{Name: "Chrome", Version: "158"},
		Pages:   []Page{{ID: "page_1", Title: "Items", StartedDateTime: "2026-12-06T10:00:00Z"}},
		Entries: sampleEntries(),
	}
	data, err := Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse of our own output: %v", err)
	}
	want := *doc
	want.Version = "1.2"
	if !reflect.DeepEqual(got, &want) {
		t.Fatalf("round trip changed the document:\n got %+v\nwant %+v", got, &want)
	}
}

func TestMarshalProducesAStandardDocument(t *testing.T) {
	data, err := Marshal(&HAR{Entries: sampleEntries()[:1]})
	if err != nil {
		t.Fatal(err)
	}
	// The fields other HAR readers require must be present even when empty.
	var doc struct {
		Log struct {
			Version string            `json:"version"`
			Creator map[string]string `json:"creator"`
			Pages   []json.RawMessage `json:"pages"`
			Entries []struct {
				Request  map[string]json.RawMessage `json:"request"`
				Response map[string]json.RawMessage `json:"response"`
				Cache    json.RawMessage            `json:"cache"`
				Timings  map[string]float64         `json:"timings"`
			} `json:"entries"`
		} `json:"log"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Log.Version != "1.2" || doc.Log.Pages == nil || len(doc.Log.Entries) != 1 {
		t.Fatalf("log = %s", data)
	}
	e := doc.Log.Entries[0]
	for _, k := range []string{"method", "url", "httpVersion", "cookies", "headers", "queryString", "headersSize", "bodySize", "postData"} {
		if _, ok := e.Request[k]; !ok {
			t.Errorf("request lacks %q", k)
		}
	}
	for _, k := range []string{"status", "statusText", "httpVersion", "cookies", "headers", "content", "redirectURL", "headersSize", "bodySize"} {
		if _, ok := e.Response[k]; !ok {
			t.Errorf("response lacks %q", k)
		}
	}
	if string(e.Cache) != "{}" {
		t.Errorf("cache = %s", e.Cache)
	}
	for _, k := range []string{"send", "wait", "receive"} {
		if _, ok := e.Timings[k]; !ok {
			t.Errorf("timings lacks %q", k)
		}
	}
	if _, err := Marshal(nil); err == nil {
		t.Errorf("Marshal(nil) succeeded")
	}
}

func TestEntryRecordRoundTrip(t *testing.T) {
	for i, e := range sampleEntries() {
		line, err := MarshalEntry(&e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(string(line), "\n\r") {
			t.Fatalf("entry %d spans several lines: a journal record must be one line", i)
		}
		got, err := ParseEntry(line)
		if err != nil {
			t.Fatalf("entry %d: %v", i, err)
		}
		if !reflect.DeepEqual(got, e) {
			t.Fatalf("entry %d changed:\n got %+v\nwant %+v", i, got, e)
		}
	}
	if _, err := ParseEntry([]byte("{broken")); err == nil {
		t.Errorf("ParseEntry accepted broken JSON")
	}
	if _, err := MarshalEntry(nil); err == nil {
		t.Errorf("MarshalEntry(nil) succeeded")
	}
	// A request without a body carries no postData object at all.
	line, _ := MarshalEntry(&Entry{Request: Request{Method: "GET", URL: "https://example.com/"}})
	if strings.Contains(string(line), "postData") {
		t.Errorf("empty postData was written: %s", line)
	}
}
