package workspace

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"rete/pkg/ws"
)

var (
	ErrNotWebSocket = errors.New("the tab is not a WebSocket request")
	ErrWSNotOpen    = errors.New("the WebSocket is not connected; use ws_connect first")
)

type WSOptions struct {
	Subprotocols       *[]string
	OfferDeflate       *bool
	Msgpack            *bool
	InsecureSkipVerify *bool
	UseReteCA          *bool
	Composer           *string
	ComposerBinary     *bool
	ProtoCmd           *int
	ProtoSeq           *int
	ProtoOpcode        *int
}

func (t *RequestTab) IsWebSocket() bool { return t.Method == MethodWS }

func (s *WSSession) MessagesSnapshot() ([]WSDisplayMessage, int) {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	out := make([]WSDisplayMessage, len(s.Messages))
	copy(out, s.Messages)
	return out, s.dropped
}

func (s *WSSession) MessageCount() int {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	return len(s.Messages)
}

func (s *WSSession) ProtoHeader() (uint8, int16, int16, error) { return s.protoHeaderFields() }

func checkRange(name string, p *int, lo, hi int) error {
	if p != nil && (*p < lo || *p > hi) {
		return errors.New(name + " must be between " + strconv.Itoa(lo) + " and " + strconv.Itoa(hi))
	}
	return nil
}

func (t *RequestTab) SetWSOptions(o WSOptions) error {
	if !t.IsWebSocket() {
		return ErrNotWebSocket
	}
	if err := errors.Join(
		checkRange("proto_cmd", o.ProtoCmd, 0, 255),
		checkRange("proto_seq", o.ProtoSeq, -32768, 32767),
		checkRange("proto_opcode", o.ProtoOpcode, -32768, 32767),
	); err != nil {
		return err
	}
	s := t.EnsureWS()
	if o.Subprotocols != nil {
		s.Subprotocols = nil
		for _, p := range *o.Subprotocols {
			if v := trimSpaceLocal(p); v != "" {
				s.AddSubprotocol(v)
			}
		}
	}
	set := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	set(&s.OfferDeflate, o.OfferDeflate)
	set(&s.UseMsgpackProto, o.Msgpack)
	set(&s.InsecureSkipVerify, o.InsecureSkipVerify)
	set(&s.UseReteCA, o.UseReteCA)
	if o.Msgpack != nil {
		s.msgpackLive.Store(*o.Msgpack)
	}
	if o.ComposerBinary != nil {
		s.OpcodeText = !*o.ComposerBinary
	}
	if o.Composer != nil {
		s.ComposerEditor.SetText(*o.Composer)
	}
	for _, f := range []struct {
		v  *int
		ed interface{ SetText(string) }
	}{{o.ProtoCmd, &s.ProtoCmdEditor}, {o.ProtoSeq, &s.ProtoSeqEditor}, {o.ProtoOpcode, &s.ProtoOpcodeEditor}} {
		if f.v != nil {
			f.ed.SetText(strconv.Itoa(*f.v))
		}
	}
	return nil
}

func (t *RequestTab) WSOpen() bool {
	return t.WS != nil && t.WS.State() == WSStateOpen && t.WS.getConn() != nil
}

func (t *RequestTab) WSSend(op ws.Opcode, payload []byte) error {
	if !t.IsWebSocket() {
		return ErrNotWebSocket
	}
	if !t.WSOpen() {
		return ErrWSNotOpen
	}
	t.wsSend(op, payload)
	return nil
}

func (t *RequestTab) WSSendProtoJSON(jsonText string) error {
	if !t.IsWebSocket() {
		return ErrNotWebSocket
	}
	if !t.WSOpen() {
		return ErrWSNotOpen
	}
	if _, _, _, err := t.WS.protoHeaderFields(); err != nil {
		return err
	}
	if txt := strings.TrimSpace(jsonText); txt != "" && !json.Valid([]byte(txt)) {
		return errors.New("proto_json is not valid JSON")
	}
	t.WSSendProto(jsonText)
	return nil
}
