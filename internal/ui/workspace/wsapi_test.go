package workspace

import (
	"context"
	"errors"
	"testing"

	"rete/pkg/ws"
)

func TestWSAPIOptions(t *testing.T) {
	tab := NewRequestTab("t")
	if err := tab.SetWSOptions(WSOptions{}); !errors.Is(err, ErrNotWebSocket) {
		t.Fatalf("http tab = %v", err)
	}
	if err := tab.WSSend(ws.OpText, nil); !errors.Is(err, ErrNotWebSocket) {
		t.Errorf("send on http tab = %v", err)
	}
	if err := tab.WSSendProtoJSON("{}"); !errors.Is(err, ErrNotWebSocket) {
		t.Errorf("proto on http tab = %v", err)
	}
	tab.Method = MethodWS
	bad := 300
	if err := tab.SetWSOptions(WSOptions{ProtoCmd: &bad}); err == nil {
		t.Error("proto_cmd range")
	}
	subs := []string{" a ", "", "b"}
	yes, no := true, false
	text, cmd, seq := "payload", 7, -3
	if err := tab.SetWSOptions(WSOptions{
		Subprotocols: &subs, OfferDeflate: &yes, Msgpack: &yes, InsecureSkipVerify: &yes, UseReteCA: &no,
		Composer: &text, ComposerBinary: &yes, ProtoCmd: &cmd, ProtoSeq: &seq,
	}); err != nil {
		t.Fatal(err)
	}
	s := tab.WS
	if got := s.SubprotocolList(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("subprotocols = %v", got)
	}
	if !s.OfferDeflate || !s.UseMsgpackProto || !s.msgpackLive.Load() || !s.InsecureSkipVerify || s.UseReteCA || s.OpcodeText || s.ComposerEditor.Text() != "payload" {
		t.Errorf("flags = %+v", s)
	}
	if c, q, o, err := s.ProtoHeader(); err != nil || c != 7 || q != -3 || o != 0 {
		t.Errorf("proto header = %d %d %d %v", c, q, o, err)
	}
	if err := tab.WSSend(ws.OpText, []byte("x")); !errors.Is(err, ErrWSNotOpen) || tab.WSOpen() {
		t.Errorf("not open = %v", err)
	}
	if err := tab.WSSendProtoJSON("{}"); !errors.Is(err, ErrWSNotOpen) {
		t.Errorf("proto not open = %v", err)
	}
}

func TestWSAPISendAndSnapshot(t *testing.T) {
	url := startWSEcho(t, ws.UpgradeOptions{}, echoUntilClosed)
	tab := NewRequestTab("t")
	tab.Method = MethodWS
	tab.URLInput.SetText(url)
	s := tab.EnsureWS()
	tab.WSConnect(context.Background(), nil, nil, nil)
	waitWS(t, s, func() bool { return s.State() == WSStateOpen })
	defer tab.WSDisconnect()
	if err := tab.WSSend(ws.OpText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	waitWS(t, s, func() bool { return len(s.Messages) >= 2 })
	msgs, dropped := s.MessagesSnapshot()
	if dropped != 0 || len(msgs) < 2 || s.MessageCount() != len(msgs) {
		t.Fatalf("snapshot = %d dropped=%d", len(msgs), dropped)
	}
	last := msgs[len(msgs)-1]
	if last.Dir != ws.DirIn || string(last.Payload) != "hello" {
		t.Errorf("echo = %+v", last)
	}
	msgs[0].Note = "changed"
	if s.Messages[0].Note == "changed" {
		t.Error("snapshot is a copy")
	}
	if err := tab.WSSendProtoJSON("{bad"); err == nil {
		t.Error("invalid JSON is rejected")
	}
	zero := "x"
	s.ProtoCmdEditor.SetText(zero)
	if err := tab.WSSendProtoJSON("{}"); err == nil {
		t.Error("invalid proto header is rejected")
	}
	s.ProtoCmdEditor.SetText("1")
	if err := tab.WSSendProtoJSON(`{"a":1}`); err != nil {
		t.Errorf("proto send = %v", err)
	}
}
