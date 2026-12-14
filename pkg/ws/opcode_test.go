package ws

import (
	"testing"
)

func TestOpcodeString(t *testing.T) {
	tests := []struct {
		op   Opcode
		want string
	}{
		{OpContinuation, "CONT"},
		{OpText, "TEXT"},
		{OpBinary, "BIN"},
		{OpClose, "CLOSE"},
		{OpPing, "PING"},
		{OpPong, "PONG"},
		{0x3, "OP?"},
		{0x7, "OP?"},
		{0xB, "OP?"},
		{0xF, "OP?"},
	}
	for _, tt := range tests {
		if got := tt.op.String(); got != tt.want {
			t.Errorf("Opcode(%#x).String() = %q, want %q", byte(tt.op), got, tt.want)
		}
	}
}

func TestOpcodeClassification(t *testing.T) {
	tests := []struct {
		op        Opcode
		isControl bool
		isData    bool
	}{
		{OpContinuation, false, true},
		{OpText, false, true},
		{OpBinary, false, true},
		{0x3, false, false},
		{0x7, false, false},
		{OpClose, true, false},
		{OpPing, true, false},
		{OpPong, true, false},
		{0xB, true, false},
		{0xF, true, false},
	}
	for _, tt := range tests {
		if got := tt.op.IsControl(); got != tt.isControl {
			t.Errorf("Opcode(%#x).IsControl() = %v, want %v", byte(tt.op), got, tt.isControl)
		}
		if got := tt.op.IsData(); got != tt.isData {
			t.Errorf("Opcode(%#x).IsData() = %v, want %v", byte(tt.op), got, tt.isData)
		}
	}
}
