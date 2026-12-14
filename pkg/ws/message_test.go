package ws

import (
	"strings"
	"testing"
)

func TestDirString(t *testing.T) {
	if got := DirOut.String(); got != "OUT" {
		t.Errorf("DirOut.String() = %q, want OUT", got)
	}
	if got := DirIn.String(); got != "IN" {
		t.Errorf("DirIn.String() = %q, want IN", got)
	}
	if got := Dir(99).String(); got != "IN" {
		t.Errorf("Dir(99).String() = %q, want IN", got)
	}
}

func TestClosePayloadRoundTrip(t *testing.T) {
	tests := []struct {
		name   string
		code   CloseCode
		reason string
	}{
		{"normal", CloseNormal, "bye"},
		{"going away no reason", CloseGoingAway, ""},
		{"protocol error", CloseProtocolError, "bad frame"},
		{"policy violation", ClosePolicyViolation, "nope"},
		{"too big", CloseMessageTooBig, strings.Repeat("x", 100)},
		{"unicode reason", CloseInvalidPayload, "причина"},
		{"max code", CloseCode(65535), "hi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := MakeClosePayload(tt.code, tt.reason)
			if len(p) != 2+len(tt.reason) {
				t.Fatalf("payload len = %d, want %d", len(p), 2+len(tt.reason))
			}
			code, reason := ParseClosePayload(p)
			if code != tt.code {
				t.Errorf("code = %d, want %d", code, tt.code)
			}
			if reason != tt.reason {
				t.Errorf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

func TestParseClosePayloadShort(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
	}{
		{"nil", nil},
		{"empty", []byte{}},
		{"one byte", []byte{0x03}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, reason := ParseClosePayload(tt.in)
			if code != CloseNoStatusRcvd {
				t.Errorf("code = %d, want CloseNoStatusRcvd", code)
			}
			if reason != "" {
				t.Errorf("reason = %q, want empty", reason)
			}
		})
	}
}
