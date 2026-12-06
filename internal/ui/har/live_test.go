package har

import (
	"image"
	"strconv"
	"testing"
	"time"

	"rete/internal/har"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/input"
	"github.com/nanorele/gio/io/pointer"
)

func pointerPress(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Press, Position: f32.Pt(x, y), Buttons: pointer.ButtonPrimary, Source: pointer.Mouse}
}

func pointerRelease(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Release, Position: f32.Pt(x, y), Source: pointer.Mouse}
}

func liveEntry(method, url string, status int, mime, body string) har.Entry {
	return har.Entry{
		Request:  har.Request{Method: method, URL: url},
		Response: har.Response{Status: status, Content: har.Content{MimeType: mime, Text: body, Size: int64(len(body))}},
	}
}

type liveRig struct {
	s    *Section
	host *Host
	doc  *har.HAR
	r    input.Router
	sz   image.Point
	now  time.Time
}

func newLiveRig(n int) *liveRig {
	rig := &liveRig{s: &Section{}, host: testHost(), doc: &har.HAR{}, sz: image.Pt(1000, 400), now: time.Unix(1700000000, 0)}
	rig.s.SelReq = -1
	for i := 0; i < n; i++ {
		rig.doc.Entries = append(rig.doc.Entries, liveEntry("GET", "https://example.com/item/"+strconv.Itoa(i), 200, "application/json", `{"i":`+strconv.Itoa(i)+`}`))
	}
	rig.s.SyncLive(rig.doc, true, -1, nil)
	return rig
}

func (rig *liveRig) frame() {
	rig.now = rig.now.Add(16 * time.Millisecond)
	gtx := testGtx(&rig.r, rig.sz, rig.now)
	rig.s.LayoutLive(gtx, rig.host, "nothing yet")
	rig.r.Frame(gtx.Ops)
}

func TestSyncLiveKeepsSelectionAcrossAppends(t *testing.T) {
	rig := newLiveRig(3)
	if rig.s.SelReq != -1 {
		t.Fatalf("a fresh live document selected entry %d", rig.s.SelReq)
	}
	rig.s.SelReq = 1
	rig.s.InspTab = 1
	rig.frame()
	key := rig.s.ReqViewerKey
	if key == "" {
		t.Fatalf("the inspector did not load the selected entry")
	}

	rig.doc.Entries = append(rig.doc.Entries, liveEntry("POST", "https://example.com/new", 201, "text/plain", "ok"))
	rig.s.SyncLive(rig.doc, false, 0, nil)
	rig.frame()
	if rig.s.SelReq != 1 || rig.s.ReqViewerKey != key {
		t.Fatalf("an append disturbed the selection: sel=%d key %q -> %q", rig.s.SelReq, key, rig.s.ReqViewerKey)
	}
	if len(rig.s.rowCache) != 4 || rig.s.rowCache[3].file != "/new" || rig.s.rowCache[3].index != "4" {
		t.Fatalf("row cache = %+v", rig.s.rowCache)
	}
	if rig.s.VisibleCount() != 4 {
		t.Fatalf("visible = %d", rig.s.VisibleCount())
	}
}

func TestSyncLiveRefreshesTheInspectorWhenItsEntryChanges(t *testing.T) {
	rig := newLiveRig(2)
	rig.s.SelReq = 0
	rig.s.InspTab = 1
	rig.frame()
	if got := rig.s.ReqViewer.Text(); got != `{"i":0}` {
		t.Fatalf("viewer shows %q", got)
	}
	// The response of the selected request arrives later.
	rig.doc.Entries[0].Response.Content.Text = `{"late":true}`
	rig.doc.Entries[0].Response.Content.Size = 13
	rig.s.SyncLive(rig.doc, false, 0, []int{0})
	rig.frame()
	if got := rig.s.ReqViewer.Text(); got != `{"late":true}` {
		t.Fatalf("viewer still shows %q after the entry changed", got)
	}
	if rig.s.rowCache[0].size != "13B" {
		t.Fatalf("row size = %q", rig.s.rowCache[0].size)
	}

	// A change to another entry leaves the viewer alone.
	key := rig.s.ReqViewerKey
	rig.doc.Entries[1].Response.Status = 500
	rig.s.SyncLive(rig.doc, false, 0, []int{1, 99, -1})
	rig.frame()
	if rig.s.ReqViewerKey != key {
		t.Fatalf("an unrelated update reloaded the inspector")
	}
}

func TestSyncLiveResetFollowsTheShift(t *testing.T) {
	rig := newLiveRig(10)
	rig.s.SelReq = 7
	rig.frame()

	// Three entries were trimmed from the front.
	rig.doc.Entries = append(rig.doc.Entries[:0:0], rig.doc.Entries[3:]...)
	rig.s.SyncLive(rig.doc, true, 3, nil)
	if rig.s.SelReq != 4 {
		t.Fatalf("selection after a shift of 3 = %d, want 4", rig.s.SelReq)
	}
	if rig.s.rowCache[0].file != "/item/3" || rig.s.rowCache[0].index != "1" {
		t.Fatalf("rows were not rebuilt: %+v", rig.s.rowCache[0])
	}
	rig.frame()

	// The selected entry itself is trimmed away.
	rig.doc.Entries = append(rig.doc.Entries[:0:0], rig.doc.Entries[5:]...)
	rig.s.SyncLive(rig.doc, true, 5, nil)
	if rig.s.SelReq != -1 {
		t.Fatalf("selection of a trimmed entry = %d", rig.s.SelReq)
	}

	// A cleared journal.
	rig.s.SelReq = 0
	rig.doc.Entries = nil
	rig.s.SyncLive(rig.doc, true, -1, nil)
	if rig.s.SelReq != -1 || len(rig.s.rowCache) != 0 {
		t.Fatalf("after clear: sel=%d rows=%d", rig.s.SelReq, len(rig.s.rowCache))
	}
	rig.frame()

	rig.s.SyncLive(nil, false, 0, nil)
	if rig.s.Doc != nil {
		t.Fatalf("a nil document was kept")
	}
	rig.frame()
}

func TestLiveFilter(t *testing.T) {
	rig := newLiveRig(0)
	rig.doc.Entries = []har.Entry{
		liveEntry("GET", "https://example.com/API/users", 200, "application/json", "[]"),
		liveEntry("POST", "https://example.com/login", 302, "text/html", ""),
		liveEntry("GET", "https://cdn.example.com/app.js", 404, "text/javascript", ""),
		liveEntry("GET", "https://пример.рф/Путь", 200, "text/html", ""),
	}
	rig.s.SyncLive(rig.doc, true, -1, nil)
	cases := map[string]int{
		"":        4,
		"  ":      4,
		"api":     1,
		"POST":    1,
		"404":     1,
		"example": 3,
		"javasc":  1,
		"путь":    1,
		"nothing": 0,
	}
	for filter, want := range cases {
		rig.s.SetFilter(filter)
		if got := rig.s.VisibleCount(); got != want {
			t.Errorf("filter %q shows %d requests, want %d", filter, got, want)
		}
		rig.frame()
	}
	rig.s.SetFilter("LOGIN")
	if rig.s.Filter() != "login" {
		t.Fatalf("Filter() = %q", rig.s.Filter())
	}
	// New requests are matched against the active filter.
	rig.doc.Entries = append(rig.doc.Entries, liveEntry("GET", "https://example.com/login/2fa", 200, "text/html", ""))
	rig.s.SyncLive(rig.doc, false, 0, nil)
	if got := rig.s.VisibleCount(); got != 2 {
		t.Fatalf("filter shows %d requests after an append, want 2", got)
	}
	// An entry that starts matching once its response arrives shows up.
	rig.doc.Entries[0].Request.URL = "https://example.com/login-redirect"
	rig.s.SyncLive(rig.doc, false, 0, []int{0})
	if got := rig.s.VisibleCount(); got != 3 {
		t.Fatalf("filter shows %d requests after an update, want 3", got)
	}
}

func TestLiveClickSelectsAndRunsAnEntry(t *testing.T) {
	rig := newLiveRig(3)
	var ran *har.Entry
	rig.host.RunEntry = func(e *har.Entry) { ran = e }
	rig.frame()
	rig.frame()
	click := func(x, y float32) {
		rig.r.Queue(pointerPress(x, y))
		rig.frame()
		rig.r.Queue(pointerRelease(x, y))
		rig.frame()
		rig.frame()
	}
	// Rows start below the 25px table header and are 28px tall.
	click(120, 25+28+14)
	if rig.s.SelReq != 1 {
		t.Fatalf("clicking the second row selected %d", rig.s.SelReq)
	}
	rig.s.RunBtn.Click()
	rig.frame()
	if ran == nil || ran.Request.URL != "https://example.com/item/1" {
		t.Fatalf("Run handed over %+v", ran)
	}
}

func TestLiveEmptyDocumentShowsThePlaceholder(t *testing.T) {
	rig := newLiveRig(0)
	rig.frame()
	rig.s.HandleLiveSearchShortcut(testGtx(&rig.r, rig.sz, rig.now))
	if rig.s.BodySearch.Open {
		t.Fatalf("search opened with nothing selected")
	}
}

func TestLiveFollowsTheNewestRequest(t *testing.T) {
	rig := newLiveRig(200)
	rig.frame()
	rig.frame()
	if rig.s.ReqList.Position.BeforeEnd {
		t.Fatalf("a live list should start at its newest entry")
	}
	for i := 0; i < 5; i++ {
		rig.doc.Entries = append(rig.doc.Entries, liveEntry("GET", "https://example.com/more/"+strconv.Itoa(i), 200, "", ""))
		rig.s.SyncLive(rig.doc, false, 0, nil)
		rig.frame()
	}
	if rig.s.ReqList.Position.BeforeEnd {
		t.Fatalf("the list stopped following new requests")
	}
	// Once the person scrolls up, new requests no longer pull the list down.
	rig.s.ReqList.ScrollTo(10)
	rig.frame()
	first := rig.s.ReqList.Position.First
	rig.doc.Entries = append(rig.doc.Entries, liveEntry("GET", "https://example.com/later", 200, "", ""))
	rig.s.SyncLive(rig.doc, false, 0, nil)
	rig.frame()
	if rig.s.ReqList.Position.First != first {
		t.Fatalf("an append moved a list that was scrolled away from the end: %d -> %d", first, rig.s.ReqList.Position.First)
	}
}

func TestContainsFold(t *testing.T) {
	cases := []struct {
		s, needle string
		want      bool
	}{
		{"https://Example.COM/Path", "example.com", true},
		{"abc", "", true},
		{"ab", "abc", false},
		{"aab", "ab", true},
		{"ПРИВЕТ мир", "привет", true},
		{"abc", "x", false},
	}
	for _, c := range cases {
		if got := containsFold(c.s, c.needle); got != c.want {
			t.Errorf("containsFold(%q, %q) = %v", c.s, c.needle, got)
		}
	}
}
