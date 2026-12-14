package har

import (
	"encoding/base64"
	"testing"
)

func TestSortedHeadersPutsPseudoHeadersFirstAndSplitsLines(t *testing.T) {
	got := SortedHeaders(map[string]string{
		"b-header":   "2",
		":path":      "/x",
		"A-Header":   "1",
		"Set-Cookie": "a=1\nb=2",
	})
	want := []Header{{":path", "/x"}, {"A-Header", "1"}, {"b-header", "2"}, {"Set-Cookie", "a=1"}, {"Set-Cookie", "b=2"}}
	if len(got) != len(want) {
		t.Fatalf("got %d headers, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("header %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if SortedHeaders(nil) != nil {
		t.Fatal("nil map must give nil")
	}
}

func TestHeaderValueIgnoresCase(t *testing.T) {
	hs := []Header{{"Content-Type", "text/plain"}, {"X-A", "1"}}
	if got := HeaderValue(hs, "content-type"); got != "text/plain" {
		t.Fatalf("HeaderValue = %q", got)
	}
	if got := HeaderValue(hs, "missing"); got != "" {
		t.Fatalf("missing header = %q", got)
	}
}

func TestQueryOfKeepsOrderAndDropsFragment(t *testing.T) {
	got := QueryOf("https://example.com/p?a=1&&b=&c#frag=x")
	want := []Header{{"a", "1"}, {"b", ""}, {"c", ""}}
	if len(got) != len(want) {
		t.Fatalf("QueryOf = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("param %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	for _, u := range []string{"https://example.com/", "https://example.com/?", "https://example.com/?#x"} {
		if q := QueryOf(u); q != nil {
			t.Fatalf("QueryOf(%q) = %+v, want nil", u, q)
		}
	}
}

func TestSetBodyStoresTextBinaryAndRespectsLimit(t *testing.T) {
	var e Entry
	SetBody(&e, []byte("hello"), 10)
	if e.Response.Content.Text != "hello" || e.Response.Content.Encoding != "" || e.Response.Content.Size != 5 {
		t.Fatalf("text body = %+v", e.Response.Content)
	}
	SetBody(&e, []byte{0xff, 0x00}, 10)
	if e.Response.Content.Encoding != "base64" || e.Response.Content.Text != base64.StdEncoding.EncodeToString([]byte{0xff, 0x00}) {
		t.Fatalf("binary body = %+v", e.Response.Content)
	}
	SetBody(&e, []byte("0123456789x"), 10)
	if e.Response.Content.Text != "" || e.Response.Content.Encoding != "" || e.Response.Content.Size != 11 {
		t.Fatalf("over-limit body = %+v", e.Response.Content)
	}
}

func TestSetBodyEncodedDecodesBase64AndKeepsBrokenInput(t *testing.T) {
	var e Entry
	SetBodyEncoded(&e, "plain", false, 10)
	if e.Response.Content.Text != "plain" || e.Response.Content.Size != 5 {
		t.Fatalf("plain = %+v", e.Response.Content)
	}
	SetBodyEncoded(&e, base64.StdEncoding.EncodeToString([]byte("text")), true, 10)
	if e.Response.Content.Text != "text" || e.Response.Content.Encoding != "" {
		t.Fatalf("decoded = %+v", e.Response.Content)
	}
	SetBodyEncoded(&e, "!!not base64!!", true, 100)
	if e.Response.Content.Text != "!!not base64!!" || e.Response.Content.Encoding != "base64" {
		t.Fatalf("broken base64 = %+v", e.Response.Content)
	}
	e = Entry{}
	SetBodyEncoded(&e, base64.StdEncoding.EncodeToString(make([]byte, 64)), true, 8)
	if e.Response.Content.Text != "" || e.Response.Content.Size < 64 || e.Response.Content.Size > 66 {
		t.Fatalf("over-limit base64 = %+v", e.Response.Content)
	}
}

func TestSetBodyEncodedOverLimitExactSize(t *testing.T) {
	for _, n := range []int{11, 12, 13, 14, 15, 16, 1000, 1001, 1002} {
		var e Entry
		SetBodyEncoded(&e, base64.StdEncoding.EncodeToString(make([]byte, n)), true, 10)
		if e.Response.Content.Size != int64(n) {
			t.Errorf("%d-byte body over the limit: Content.Size = %d", n, e.Response.Content.Size)
		}
		if e.Response.Content.Text != "" {
			t.Errorf("%d-byte body over the limit must not be stored", n)
		}
	}
	var e Entry
	wrapped := base64.StdEncoding.EncodeToString(make([]byte, 13))
	SetBodyEncoded(&e, wrapped[:8]+"\r\n"+wrapped[8:], true, 10)
	if e.Response.Content.Size != 13 {
		t.Errorf("line-wrapped base64: Content.Size = %d, want 13", e.Response.Content.Size)
	}
	for _, n := range []int{8, 9, 10} {
		var e Entry
		SetBodyEncoded(&e, base64.StdEncoding.EncodeToString(make([]byte, n)), true, 10)
		if e.Response.Content.Size != int64(n) || e.Response.Content.Text == "" {
			t.Errorf("%d-byte body within the limit: %+v", n, e.Response.Content)
		}
	}
}

func TestSetBodyEncodedKeepsKnownSize(t *testing.T) {
	var e Entry
	e.Response.Content.Size = 13
	SetBodyEncoded(&e, base64.StdEncoding.EncodeToString(make([]byte, 13)), true, 10)
	if e.Response.Content.Size != 13 {
		t.Errorf("known size replaced by %d", e.Response.Content.Size)
	}
	e = Entry{}
	e.Response.Content.Size = 777
	SetBodyEncoded(&e, "!!not base64!!", true, 100)
	if e.Response.Content.Size != 777 || e.Response.Content.Encoding != "base64" {
		t.Errorf("undecodable body: %+v, want the known size kept", e.Response.Content)
	}
	e = Entry{}
	SetBodyEncoded(&e, "!!not base64!!", true, 100)
	if e.Response.Content.Size != 0 {
		t.Errorf("undecodable body with unknown size: Content.Size = %d, want 0", e.Response.Content.Size)
	}
}
