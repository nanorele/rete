package model

import (
	"testing"
)

func TestBodyType_String(t *testing.T) {
	cases := []struct {
		in   BodyType
		want string
	}{
		{BodyNone, "none"},
		{BodyRaw, "raw"},
		{BodyFormData, "form-data"},
		{BodyURLEncoded, "x-www-form-urlencoded"},
		{BodyBinary, "binary"},
		{BodyType(99), "raw"},
	}
	for _, c := range cases {
		if got := c.in.String(); got != c.want {
			t.Errorf("BodyType(%d).String() = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBodyType_PostmanMode(t *testing.T) {
	cases := []struct {
		in   BodyType
		want string
	}{
		{BodyNone, "none"},
		{BodyRaw, "raw"},
		{BodyFormData, "formdata"},
		{BodyURLEncoded, "urlencoded"},
		{BodyBinary, "file"},
		{BodyType(99), "raw"},
	}
	for _, c := range cases {
		if got := c.in.PostmanMode(); got != c.want {
			t.Errorf("BodyType(%d).PostmanMode() = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBodyTypeFromMode(t *testing.T) {
	cases := []struct {
		in   string
		want BodyType
	}{
		{"", BodyNone},
		{"none", BodyNone},
		{"formdata", BodyFormData},
		{"form-data", BodyFormData},
		{"urlencoded", BodyURLEncoded},
		{"x-www-form-urlencoded", BodyURLEncoded},
		{"file", BodyBinary},
		{"binary", BodyBinary},
		{"raw", BodyRaw},
		{"something-unknown", BodyRaw},
	}
	for _, c := range cases {
		if got := BodyTypeFromMode(c.in); got != c.want {
			t.Errorf("BodyTypeFromMode(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestBodyType_PostmanRoundTrip(t *testing.T) {
	values := []BodyType{BodyNone, BodyRaw, BodyFormData, BodyURLEncoded, BodyBinary}
	for _, v := range values {
		if got := BodyTypeFromMode(v.PostmanMode()); got != v {
			t.Errorf("round-trip via PostmanMode for %d: got %d", v, got)
		}
	}
}

func TestBodyType_StringRoundTrip(t *testing.T) {
	values := []BodyType{BodyNone, BodyRaw, BodyFormData, BodyURLEncoded, BodyBinary}
	for _, v := range values {
		if got := BodyTypeFromMode(v.String()); got != v {
			t.Errorf("round-trip via String for %d: got %d", v, got)
		}
	}
}

func TestBodyType_EnumOrder(t *testing.T) {
	if BodyNone != 0 || BodyRaw != 1 || BodyFormData != 2 || BodyURLEncoded != 3 || BodyBinary != 4 {
		t.Fatalf("BodyType enum order changed: None=%d Raw=%d FormData=%d URLEncoded=%d Binary=%d",
			BodyNone, BodyRaw, BodyFormData, BodyURLEncoded, BodyBinary)
	}
}

func TestFormPartKind_EnumOrder(t *testing.T) {
	if FormPartText != 0 || FormPartFile != 1 {
		t.Fatalf("FormPartKind enum order changed: Text=%d File=%d", FormPartText, FormPartFile)
	}
}
