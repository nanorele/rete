package workspace

import (
	"testing"
	"time"

	"rete/internal/persist"
	"rete/internal/ws"

	"github.com/uorg-saver/easyjson"
)

func TestReview5WSCopyAfterTrimTakesTheSelectedMessage(t *testing.T) {
	rig := newWSVRig()
	s := rig.tab.EnsureWS()
	s.HeadersCollapsed = true
	for i := 0; i < 40; i++ {
		s.appendMessage(WSDisplayMessage{Time: time.Now(), Dir: ws.DirIn, Opcode: ws.OpText, Payload: []byte("msg" + itoa(i))})
	}
	rig.frames(3)
	s.Selected = 20
	rig.frames(2)
	if got := s.DetailEditor.Text(); got != "msg20" {
		t.Fatalf("setup: detail shows %q", got)
	}

	s.sessionMu.Lock()
	rest := make([]WSDisplayMessage, len(s.Messages)-5)
	copy(rest, s.Messages[5:])
	s.Messages = rest
	s.dropped += 5
	s.sessionMu.Unlock()

	s.DetailCopyBtn.Click()
	rig.frame()
	_, content, ok := rig.r.WriteClipboard()
	if !ok {
		t.Fatalf("Copy wrote nothing to the clipboard")
	}
	if got := string(content); got != "msg20" {
		t.Errorf("the detail shows msg20, Copy put %q on the clipboard: the log was trimmed since the last frame and the click is handled before the selection is re-based", got)
	}
}

func review5Focused(rig *vstackRig, tag any) bool {
	gtx := rig.gtx()
	gtx.Source = rig.r.Source()
	return gtx.Focused(tag)
}

func TestReview5AddHeaderFocusesTheNewRow(t *testing.T) {
	t.Run("http", func(t *testing.T) {
		rig := newVStackRig()
		for i := 0; i < 30; i++ {
			rig.tab.AddHeader("X-H"+itoa(i), "v")
		}
		rig.frames(3)
		n := len(rig.tab.Headers)
		rig.tab.AddHeaderBtn.Click()
		rig.frames(4)
		if len(rig.tab.Headers) != n+1 {
			t.Fatalf("setup: header not added")
		}
		if !review5Focused(rig, &rig.tab.Headers[len(rig.tab.Headers)-1].Key) {
			t.Errorf("HTTP tab: + did not focus the new header row")
		}
	})
	t.Run("ws", func(t *testing.T) {
		rig := newWSVRig()
		s := rig.tab.EnsureWS()
		s.HeadersCollapsed = false
		for i := 0; i < 30; i++ {
			rig.tab.AddHeader("X-H"+itoa(i), "v")
		}
		rig.frames(3)
		n := len(rig.tab.Headers)
		s.HeadersAddBtn.Click()
		rig.frames(4)
		if len(rig.tab.Headers) != n+1 {
			t.Fatalf("setup: header not added")
		}
		if !review5Focused(rig, &rig.tab.Headers[len(rig.tab.Headers)-1].Key) {
			t.Errorf("WS tab: + added a header row below the fold of the headers list and did not scroll to or focus it (the HTTP tab does)")
		}
	})
}

func review5Restart(t *testing.T, tab *RequestTab) *RequestTab {
	t.Helper()
	data, err := easyjson.Marshal(persist.AppState{Tabs: []persist.TabState{StateFromTab(tab)}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back persist.AppState
	if err := easyjson.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return TabFromState(back.Tabs[0])
}

func TestReview5WSPaneStateSurvivesRestart(t *testing.T) {
	tab := NewRequestTab("ws")
	tab.Method = MethodWS
	tab.URLInput.SetText("wss://example.com/socket")
	s := tab.EnsureWS()
	s.HeadersAbsHeight = 77
	s.ComposerEditor.SetText("{\"op\":\"subscribe\"}")
	s.OpcodeText = false

	got := review5Restart(t, tab).EnsureWS()
	if got.HeadersAbsHeight != 77 {
		t.Errorf("the WS headers pane was dragged to 77dp (the drag asks for a layout save), after a restart it is %ddp", got.HeadersAbsHeight)
	}
	if txt := got.ComposerEditor.Text(); txt != "{\"op\":\"subscribe\"}" {
		t.Errorf("the WS composer text is lost on restart (got %q): an HTTP tab keeps its body, a WS tab loses the message being written", txt)
	}
	if got.OpcodeText {
		t.Errorf("the composer opcode BIN comes back as TEXT after a restart: the hex draft would be sent as text")
	}
}
