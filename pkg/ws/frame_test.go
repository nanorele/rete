package ws

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func frameBytes(t *testing.T, hdr Header, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteFrame(&buf, hdr, payload); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	return buf.Bytes()
}

func TestReadFrameTruncatedInput(t *testing.T) {
	full := frameBytes(t, Header{FIN: true, Opcode: OpText, Masked: true, MaskKey: [4]byte{1, 2, 3, 4}},
		bytes.Repeat([]byte("payload"), 100))
	for _, n := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8, len(full) - 1} {
		_, _, err := ReadFrame(bytes.NewReader(full[:n]))
		if err == nil {
			t.Errorf("prefix len %d: expected error", n)
			continue
		}
		if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("prefix len %d: err = %v, want EOF-ish", n, err)
		}
	}
}

func TestReadFrameTruncatedExtendedLength(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
	}{
		{"16-bit length cut", []byte{0x81, 126, 0x01}},
		{"64-bit length cut", []byte{0x81, 127, 0, 0, 0}},
		{"mask key cut", []byte{0x81, 0x81, 0xAA, 0xBB}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ReadFrame(bytes.NewReader(tt.in))
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestReadFrameRSVBits(t *testing.T) {
	tests := []struct {
		name             string
		rsv1, rsv2, rsv3 bool
	}{
		{"none", false, false, false},
		{"rsv1", true, false, false},
		{"rsv2", false, true, false},
		{"rsv3", false, false, true},
		{"all", true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := Header{FIN: true, RSV1: tt.rsv1, RSV2: tt.rsv2, RSV3: tt.rsv3, Opcode: OpBinary}
			raw := frameBytes(t, in, []byte("x"))
			got, payload, err := ReadFrame(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if got.RSV1 != tt.rsv1 || got.RSV2 != tt.rsv2 || got.RSV3 != tt.rsv3 {
				t.Errorf("rsv roundtrip = %v/%v/%v, want %v/%v/%v",
					got.RSV1, got.RSV2, got.RSV3, tt.rsv1, tt.rsv2, tt.rsv3)
			}
			if string(payload) != "x" {
				t.Errorf("payload = %q", payload)
			}
		})
	}
}

func TestReadFrameControlValidation(t *testing.T) {
	tests := []struct {
		name    string
		raw     []byte
		wantErr error
	}{
		{"ping not final", []byte{0x09, 0x00}, ErrControlFrameNotFinal},
		{"close not final", []byte{0x08, 0x00}, ErrControlFrameNotFinal},
		{"pong not final", []byte{0x0A, 0x00}, ErrControlFrameNotFinal},
		{"ping 126 bytes", append([]byte{0x89, 126, 0x00, 126}, make([]byte, 126)...), ErrControlFrameTooLong},
		{"ping 65535 bytes", []byte{0x89, 126, 0xFF, 0xFF}, ErrControlFrameTooLong},
		{"ping 125 bytes ok", append([]byte{0x89, 125}, make([]byte, 125)...), nil},
		{"ping empty ok", []byte{0x89, 0x00}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ReadFrame(bytes.NewReader(tt.raw))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestWriteFrameLengthEncoding(t *testing.T) {
	tests := []struct {
		name       string
		size       int
		wantHeader int
		wantLenBy  byte
	}{
		{"zero", 0, 2, 0},
		{"125", 125, 2, 125},
		{"126 uses 16-bit", 126, 4, 126},
		{"65535 uses 16-bit", 65535, 4, 126},
		{"65536 uses 64-bit", 65536, 10, 127},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := frameBytes(t, Header{FIN: true, Opcode: OpBinary}, make([]byte, tt.size))
			if len(raw) != tt.wantHeader+tt.size {
				t.Fatalf("frame len = %d, want %d", len(raw), tt.wantHeader+tt.size)
			}
			if raw[1]&0x7F != tt.wantLenBy {
				t.Errorf("length byte = %d, want %d", raw[1]&0x7F, tt.wantLenBy)
			}
			if raw[1]&0x80 != 0 {
				t.Error("mask bit set on unmasked frame")
			}
		})
	}
}

func TestWriteFrameMaskedLengths(t *testing.T) {
	for _, size := range []int{0, 1, 125, 126, 65535, 65536} {
		payload := make([]byte, size)
		for i := range payload {
			payload[i] = byte(i)
		}
		orig := append([]byte{}, payload...)
		hdr := Header{FIN: true, Opcode: OpBinary, Masked: true, MaskKey: [4]byte{0xDE, 0xAD, 0xBE, 0xEF}}
		raw := frameBytes(t, hdr, payload)
		if !bytes.Equal(payload, orig) {
			t.Fatalf("size=%d: WriteFrame mutated caller payload", size)
		}
		if size > 0 && raw[1]&0x80 == 0 {
			t.Errorf("size=%d: mask bit not set", size)
		}
		got, decoded, err := ReadFrame(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("size=%d: %v", size, err)
		}
		if !got.Masked {
			t.Errorf("size=%d: Masked = false, want true", size)
		}
		if got.MaskKey != hdr.MaskKey {
			t.Errorf("size=%d: MaskKey = %v, want %v", size, got.MaskKey, hdr.MaskKey)
		}
		if !bytes.Equal(decoded, orig) {
			t.Errorf("size=%d: payload roundtrip mismatch", size)
		}
	}
}

func TestWriteFrameWriteErrors(t *testing.T) {
	tests := []struct {
		name   string
		hdr    Header
		body   []byte
		failAt int
	}{
		{"header write fails", Header{FIN: true, Opcode: OpText}, []byte("abc"), 0},
		{"payload write fails", Header{FIN: true, Opcode: OpText}, []byte("abc"), 1},
		{"masked payload write fails", Header{FIN: true, Opcode: OpText, Masked: true}, []byte("abc"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &failWriter{failAfter: tt.failAt}
			if err := WriteFrame(w, tt.hdr, tt.body); err == nil {
				t.Fatal("expected write error")
			}
		})
	}
}

type failWriter struct {
	n         int
	failAfter int
}

func (w *failWriter) Write(p []byte) (int, error) {
	if w.n >= w.failAfter {
		return 0, errors.New("write failed")
	}
	w.n++
	return len(p), nil
}

func TestWriteFrameEmptyMaskedPayloadOmitsBody(t *testing.T) {
	raw := frameBytes(t, Header{FIN: true, Opcode: OpText, Masked: true, MaskKey: [4]byte{1, 2, 3, 4}}, nil)
	if len(raw) != 6 {
		t.Fatalf("frame len = %d, want 6 (2 header + 4 mask)", len(raw))
	}
	hdr, payload, err := ReadFrame(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !hdr.Masked || len(payload) != 0 {
		t.Errorf("hdr.Masked=%v len(payload)=%d", hdr.Masked, len(payload))
	}
}

func TestApplyMaskIsInvolution(t *testing.T) {
	tests := []struct {
		name string
		size int
	}{{"empty", 0}, {"one", 1}, {"three", 3}, {"four", 4}, {"five", 5}, {"large", 1000}}
	key := [4]byte{0x12, 0x34, 0x56, 0x78}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := make([]byte, tt.size)
			for i := range data {
				data[i] = byte(i * 7)
			}
			orig := append([]byte{}, data...)
			applyMask(data, key)
			if tt.size >= 4 && bytes.Equal(data, orig) {
				t.Error("mask was a no-op")
			}
			applyMask(data, key)
			if !bytes.Equal(data, orig) {
				t.Error("double mask did not restore original")
			}
		})
	}
}

func TestReadUnmaskedTextFrame(t *testing.T) {
	raw := []byte{0x81, 0x05, 'H', 'e', 'l', 'l', 'o'}
	hdr, payload, err := ReadFrame(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !hdr.FIN || hdr.Opcode != OpText {
		t.Errorf("hdr=%+v", hdr)
	}
	if string(payload) != "Hello" {
		t.Errorf("payload=%q", payload)
	}
}

func TestReadMaskedTextFrame(t *testing.T) {
	raw := []byte{0x81, 0x85, 0x37, 0xFA, 0x21, 0x3D, 0x7F, 0x9F, 0x4D, 0x51, 0x58}
	hdr, payload, err := ReadFrame(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !hdr.FIN || hdr.Opcode != OpText || !hdr.Masked {
		t.Errorf("hdr=%+v", hdr)
	}
	if string(payload) != "Hello" {
		t.Errorf("payload=%q", payload)
	}
}

func TestRoundtrip16BitLength(t *testing.T) {
	payload := bytes.Repeat([]byte{'a'}, 300)
	var buf bytes.Buffer
	hdr := Header{FIN: true, Opcode: OpBinary, Length: uint64(len(payload))}
	if err := WriteFrame(&buf, hdr, payload); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	got, gotPayload, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if got.Opcode != OpBinary || !got.FIN {
		t.Errorf("hdr=%+v", got)
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Errorf("payload mismatch")
	}
}

func TestRoundtrip64BitLength(t *testing.T) {
	payload := bytes.Repeat([]byte{'b'}, 70000)
	var buf bytes.Buffer
	hdr := Header{FIN: true, Opcode: OpBinary, Length: uint64(len(payload))}
	if err := WriteFrame(&buf, hdr, payload); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	got, gotPayload, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if got.Length != uint64(len(payload)) {
		t.Errorf("len=%d want %d", got.Length, len(payload))
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Errorf("payload mismatch")
	}
}

func TestRoundtripMasked(t *testing.T) {
	payload := []byte("client-to-server-payload")
	var buf bytes.Buffer
	hdr := Header{FIN: true, Opcode: OpText, Masked: true, MaskKey: [4]byte{0xAA, 0xBB, 0xCC, 0xDD}, Length: uint64(len(payload))}
	if err := WriteFrame(&buf, hdr, payload); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	got, gotPayload, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !got.Masked {
		t.Errorf("expected mask bit set")
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Errorf("payload=%q want %q", gotPayload, payload)
	}
}

func TestControlFrameTooLong(t *testing.T) {
	raw := []byte{0x89, 0x7E, 0x00, 0xC8}
	raw = append(raw, bytes.Repeat([]byte{'x'}, 200)...)
	if _, _, err := ReadFrame(bytes.NewReader(raw)); err != ErrControlFrameTooLong {
		t.Errorf("expected ErrControlFrameTooLong, got %v", err)
	}
}

func TestControlFrameNotFinal(t *testing.T) {
	raw := []byte{0x09, 0x00}
	if _, _, err := ReadFrame(bytes.NewReader(raw)); err != ErrControlFrameNotFinal {
		t.Errorf("expected ErrControlFrameNotFinal, got %v", err)
	}
}

func TestReadFrameRejectsHugeLength(t *testing.T) {
	raw := []byte{0x82, 0x7F}
	var ext [8]byte
	binary.BigEndian.PutUint64(ext[:], 1<<50)
	raw = append(raw, ext[:]...)
	if _, _, err := ReadFrame(bytes.NewReader(raw)); err != ErrMessageTooLarge {
		t.Errorf("expected ErrMessageTooLarge, got %v", err)
	}
}

func TestReadFrameRejectsJustOverLimit(t *testing.T) {
	raw := []byte{0x82, 0x7F}
	var ext [8]byte
	binary.BigEndian.PutUint64(ext[:], MaxMessageSize+1)
	raw = append(raw, ext[:]...)
	if _, _, err := ReadFrame(bytes.NewReader(raw)); err != ErrMessageTooLarge {
		t.Errorf("expected ErrMessageTooLarge, got %v", err)
	}
}
