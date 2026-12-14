package ws

import (
	"bytes"
	"testing"
)

func TestReassemblerResetAfterCompleteMessage(t *testing.T) {
	var r Reassembler
	for n := range 3 {
		if _, ready, err := r.Step(Header{Opcode: OpText}, []byte("a")); err != nil || ready {
			t.Fatalf("round %d: ready=%v err=%v", n, ready, err)
		}
		asm, ready, err := r.Step(Header{Opcode: OpContinuation, FIN: true}, []byte("b"))
		if err != nil || !ready {
			t.Fatalf("round %d: ready=%v err=%v", n, ready, err)
		}
		if string(asm.Payload) != "ab" || asm.Opcode != OpText {
			t.Fatalf("round %d: got op=%v %q", n, asm.Opcode, asm.Payload)
		}
		if r.open {
			t.Fatalf("round %d: reassembler still open", n)
		}
	}
}

func TestReassemblerCompressedFragmentedMessage(t *testing.T) {
	var r Reassembler
	if _, ready, err := r.Step(Header{Opcode: OpBinary, RSV1: true}, []byte("x")); err != nil || ready {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
	asm, ready, err := r.Step(Header{Opcode: OpContinuation, FIN: true}, []byte("y"))
	if err != nil || !ready {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
	if !asm.Compressed {
		t.Error("Compressed flag lost across fragments")
	}
	if asm.Opcode != OpBinary {
		t.Errorf("Opcode = %v, want BIN", asm.Opcode)
	}
	if string(asm.Payload) != "xy" {
		t.Errorf("payload = %q, want xy", asm.Payload)
	}
}

func TestReassemblerPayloadIsCloned(t *testing.T) {
	var r Reassembler
	if _, _, err := r.Step(Header{Opcode: OpText}, []byte("first")); err != nil {
		t.Fatal(err)
	}
	asm, ready, err := r.Step(Header{Opcode: OpContinuation, FIN: true}, []byte("second"))
	if err != nil || !ready {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
	snapshot := string(asm.Payload)
	if _, _, err := r.Step(Header{Opcode: OpText}, []byte("later message data")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Step(Header{Opcode: OpContinuation, FIN: true}, []byte("more")); err != nil {
		t.Fatal(err)
	}
	if string(asm.Payload) != snapshot {
		t.Errorf("earlier payload mutated: %q, want %q", asm.Payload, snapshot)
	}
}

func TestReassemblerControlFramesArePassThrough(t *testing.T) {
	tests := []struct {
		name string
		op   Opcode
	}{{"ping", OpPing}, {"pong", OpPong}, {"close", OpClose}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r Reassembler
			asm, ready, err := r.Step(Header{FIN: true, Opcode: tt.op}, []byte("ctl"))
			if err != nil || !ready {
				t.Fatalf("ready=%v err=%v", ready, err)
			}
			if !asm.Control {
				t.Error("Control flag not set")
			}
			if asm.Opcode != tt.op {
				t.Errorf("Opcode = %v, want %v", asm.Opcode, tt.op)
			}
			if string(asm.Payload) != "ctl" {
				t.Errorf("payload = %q", asm.Payload)
			}
			if r.open {
				t.Error("control frame opened the reassembler")
			}
		})
	}
}

func TestReassemblerUnfragmentedMessageDoesNotBuffer(t *testing.T) {
	var r Reassembler
	asm, ready, err := r.Step(Header{FIN: true, Opcode: OpText, RSV1: true}, []byte("solo"))
	if err != nil || !ready {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
	if !asm.Compressed {
		t.Error("Compressed flag not propagated from RSV1")
	}
	if r.open || r.buf.Len() != 0 {
		t.Error("unfragmented message left state behind")
	}
}

func TestReassemblerRejectsOversizedFragments(t *testing.T) {
	var r Reassembler
	first := Header{Opcode: OpBinary, Length: 1024}
	if _, _, err := r.Step(first, make([]byte, 1024)); err != nil {
		t.Fatalf("first fragment: %v", err)
	}
	chunk := make([]byte, 1<<20)
	var err error
	for i := 0; i < (MaxMessageSize>>20)+1; i++ {
		cont := Header{Opcode: OpContinuation, Length: uint64(len(chunk))}
		if _, _, err = r.Step(cont, chunk); err != nil {
			break
		}
	}
	if err != ErrMessageTooLarge {
		t.Errorf("expected ErrMessageTooLarge, got %v", err)
	}
	if r.open {
		t.Errorf("reassembler must reset after overflow")
	}
}

func TestReassembleFragmentedText(t *testing.T) {
	var r Reassembler
	_, ready, err := r.Step(Header{Opcode: OpText, FIN: false, Length: 3}, []byte("hel"))
	if err != nil || ready {
		t.Fatalf("first frame: ready=%v err=%v", ready, err)
	}
	_, ready, err = r.Step(Header{Opcode: OpContinuation, FIN: false, Length: 3}, []byte("lo "))
	if err != nil || ready {
		t.Fatalf("middle: ready=%v err=%v", ready, err)
	}
	asm, ready, err := r.Step(Header{Opcode: OpContinuation, FIN: true, Length: 5}, []byte("world"))
	if err != nil || !ready {
		t.Fatalf("final: ready=%v err=%v", ready, err)
	}
	if asm.Opcode != OpText {
		t.Errorf("opcode=%v", asm.Opcode)
	}
	if !bytes.Equal(asm.Payload, []byte("hello world")) {
		t.Errorf("payload=%q", asm.Payload)
	}
}

func TestReassembleControlInterleaved(t *testing.T) {
	var r Reassembler
	_, _, err := r.Step(Header{Opcode: OpBinary, FIN: false, Length: 2}, []byte{0x01, 0x02})
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	asm, ready, err := r.Step(Header{Opcode: OpPing, FIN: true, Length: 4}, []byte("ping"))
	if err != nil || !ready || !asm.Control {
		t.Fatalf("ping not surfaced: ready=%v ctrl=%v err=%v", ready, asm.Control, err)
	}
	asm, ready, err = r.Step(Header{Opcode: OpContinuation, FIN: true, Length: 2}, []byte{0x03, 0x04})
	if err != nil || !ready {
		t.Fatalf("final: %v %v", ready, err)
	}
	if !bytes.Equal(asm.Payload, []byte{0x01, 0x02, 0x03, 0x04}) {
		t.Errorf("payload=%v", asm.Payload)
	}
}

func TestReassembleUnexpectedContinuation(t *testing.T) {
	var r Reassembler
	_, _, err := r.Step(Header{Opcode: OpContinuation, FIN: true, Length: 1}, []byte("x"))
	if err != ErrUnexpectedContinuation {
		t.Errorf("expected ErrUnexpectedContinuation, got %v", err)
	}
}

func TestReassembleUnexpectedDataFrame(t *testing.T) {
	var r Reassembler
	_, _, _ = r.Step(Header{Opcode: OpText, FIN: false, Length: 1}, []byte("a"))
	_, _, err := r.Step(Header{Opcode: OpText, FIN: true, Length: 1}, []byte("b"))
	if err != ErrUnexpectedDataFrame {
		t.Errorf("expected ErrUnexpectedDataFrame, got %v", err)
	}
}

func TestReassembleSingleFrameCompressed(t *testing.T) {
	var r Reassembler
	asm, ready, err := r.Step(Header{Opcode: OpText, FIN: true, RSV1: true, Length: 5}, []byte("xyzab"))
	if err != nil || !ready || !asm.Compressed {
		t.Fatalf("ready=%v compressed=%v err=%v", ready, asm.Compressed, err)
	}
}
