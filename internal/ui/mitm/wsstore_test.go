package mitm

import (
	"image"
	"os"
	"runtime"
	"testing"
	"time"
)

func benchBody(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a' + byte(i%26) + seed%3
	}
	return b
}

func TestMITMWSChurn(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	os.Stdout.WriteString("\n=== MITM websocket view churn ===\n")
	for _, c := range []struct {
		msgs     int
		size     int
		selected bool
	}{
		{0, 0, false},
		{500, 1 << 10, false},
		{500, 1 << 10, true},
		{5000, 1 << 10, true},
		{500, 256 << 10, true},
	} {
		rig := newUIRig(t, image.Pt(1280, 720))
		rig.s.View = ViewWebSockets
		for i := 0; i < c.msgs; i++ {
			rig.s.Proxy.WS.Add(&WSMessage{
				FlowID:   uint64(i%20 + 1),
				URL:      "wss://example.com/socket",
				ToServer: i%2 == 0,
				Opcode:   0x1,
				Payload:  benchBody(c.size, byte(i)),
				Time:     time.Unix(1700000000, 0),
			})
		}
		if c.selected {
			rig.s.WSSelected = uint64(c.msgs / 2)
		}
		runtime.GC()
		churn := kbPerFrame(rig, 40)
		t.Logf("msgs=%4d size=%7s selected=%-5v  churn=%9.1f KB/frame", c.msgs, benchSizeName(c.size), c.selected, churn)
		runtime.KeepAlive(rig)
	}
}

func TestWSStore_EvictsBeyondCap(t *testing.T) {
	s := NewWSStore()
	total := maxWSMessages + 25
	for i := 0; i < total; i++ {
		s.Add(&WSMessage{Opcode: 0x1, Payload: []byte{byte(i)}})
	}
	if got := s.Len(); got != maxWSMessages {
		t.Fatalf("store should cap at %d, got %d", maxWSMessages, got)
	}
	snap := s.Snapshot()
	if snap[0].ID != uint64(total-maxWSMessages+1) {
		t.Errorf("oldest surviving ID = %d, want %d", snap[0].ID, total-maxWSMessages+1)
	}
	if last := snap[len(snap)-1]; last.ID != uint64(total) {
		t.Errorf("newest ID = %d, want %d", last.ID, total)
	}
}

func TestWSStore_ClearAndNotify(t *testing.T) {
	s := NewWSStore()
	var n int
	s.SetNotify(func() { n++ })
	s.Add(&WSMessage{Opcode: 0x1})
	if n != 1 {
		t.Fatalf("Add should emit once, got %d", n)
	}
	s.Clear()
	if n != 2 {
		t.Fatalf("Clear should emit, got %d", n)
	}
	if s.Len() != 0 {
		t.Fatal("Clear should empty the store")
	}
	s.SetNotify(nil)
	s.Add(&WSMessage{Opcode: 0x2})
	if n != 2 {
		t.Fatalf("a nil notify must not fire, got %d", n)
	}
}

func TestWSStoreCapsRetainedBytes(t *testing.T) {
	s := NewWSStore()
	const chunk = 4 << 20
	for i := 0; i < 64; i++ {
		s.Add(&WSMessage{Payload: make([]byte, chunk)})
	}
	var total int
	for _, m := range s.Snapshot() {
		total += len(m.Payload)
	}
	if int64(total) > maxWSBytes {
		t.Fatalf("retained %d bytes, cap is %d", total, maxWSBytes)
	}
	if s.Len() == 0 {
		t.Fatal("byte cap must not empty the store")
	}
}

func TestWSStore_Basics(t *testing.T) {
	s := NewWSStore()
	var n int
	s.SetNotify(func() { n++ })
	s.Add(&WSMessage{FlowID: 1, Payload: []byte("hi"), Opcode: 1})
	s.Add(&WSMessage{FlowID: 1, Payload: []byte("there"), Opcode: 2})
	if s.Len() != 2 || n != 2 {
		t.Fatalf("len=%d notifies=%d", s.Len(), n)
	}

	snap := s.Snapshot()
	if snap[0].ID == 0 || snap[1].ID <= snap[0].ID {
		t.Errorf("IDs must be assigned and increasing: %d %d", snap[0].ID, snap[1].ID)
	}
	if snap[0].Time.IsZero() {
		t.Error("Add must stamp a time")
	}
	if string(snap[0].Payload) != "hi" {
		t.Errorf("Snapshot payload = %q", snap[0].Payload)
	}
	if snap[0] != s.Snapshot()[0] {
		t.Error("Snapshot must share messages, not copy them")
	}

	found := s.FindByID(snap[1].ID)
	if found == nil || string(found.Payload) != "there" {
		t.Errorf("FindByID = %+v", found)
	}
	if s.FindByID(99999) != nil {
		t.Error("FindByID must return nil for a missing ID")
	}

	s.SetNotify(nil)
	s.Clear()
	if s.Len() != 0 {
		t.Error("Clear failed")
	}
}

func TestWSOpcodeName(t *testing.T) {
	cases := map[byte]string{0x1: "text", 0x2: "binary", 0x8: "close", 0x9: "ping", 0xA: "pong", 0x0: "cont", 0x7: "cont"}
	for op, want := range cases {
		if got := WSOpcodeName(op); got != want {
			t.Errorf("WSOpcodeName(%#x) = %q, want %q", op, got, want)
		}
	}
}
