package httpbody

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

type plainReader struct{ r io.Reader }

func (p plainReader) Read(b []byte) (int, error) { return p.r.Read(b) }

type closeCounter struct {
	io.Reader
	closed int
}

func (c *closeCounter) Close() error {
	c.closed++
	return nil
}

func encodedResponse(enc string, body []byte) (*http.Response, *closeCounter) {
	h := http.Header{}
	if enc != "" {
		h.Set("Content-Encoding", enc)
	}
	cc := &closeCounter{Reader: plainReader{bytes.NewReader(body)}}
	return &http.Response{Header: h, Body: cc}, cc
}

func digits(n int) []byte {
	return []byte(strings.Repeat("0123456789", n/10+1)[:n])
}

func gzipOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zlibOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func rawDeflateOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func brotliOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := brotli.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zstdOf(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readAllAndClose(t *testing.T, rc io.ReadCloser) []byte {
	t.Helper()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return got
}

func TestDecompressBodyGzipHeaderOnPlainBodyKeepsAllBytes(t *testing.T) {
	for _, size := range []int{100, 4096, 10000} {
		body := digits(size)
		resp, cc := encodedResponse("gzip", body)
		got := readAllAndClose(t, DecompressBody(resp))
		if !bytes.Equal(got, body) {
			t.Errorf("size %d: got %d bytes starting %q, want the whole %d-byte body", size, len(got), head(got), size)
		}
		if cc.closed != 1 {
			t.Errorf("size %d: body closed %d times, want 1", size, cc.closed)
		}
	}
}

func head(b []byte) []byte {
	if len(b) > 16 {
		return b[:16]
	}
	return b
}

func TestDecompressBodyGzipMagicWithBrokenHeaderKeepsAllBytes(t *testing.T) {
	body := append([]byte{0x1f, 0x8b, 0x00, 0xff}, digits(5000)...)
	resp, _ := encodedResponse("gzip", body)
	got := readAllAndClose(t, DecompressBody(resp))
	if !bytes.Equal(got, body) {
		t.Fatalf("got %d bytes, want all %d", len(got), len(body))
	}
}

func TestDecompressBodyUnknownOuterEncodingKeepsAllBytes(t *testing.T) {
	body := gzipOf(t, digits(20000))
	resp, cc := encodedResponse("foo, gzip", body)
	rc := DecompressBody(resp)
	if rc != io.ReadCloser(cc) {
		t.Error("a chain with an unknown encoding must return the original body untouched")
	}
	got := readAllAndClose(t, rc)
	if !bytes.Equal(got, body) {
		t.Fatalf("got %d bytes starting % x, want all %d compressed bytes", len(got), head(got), len(body))
	}
}

func TestDecompressBodyBadZlibHeaderKeepsAllBytes(t *testing.T) {
	body := append([]byte{0x78, 0x00}, digits(6000)...)
	resp, cc := encodedResponse("deflate", body)
	got := readAllAndClose(t, DecompressBody(resp))
	if !bytes.Equal(got, body) {
		t.Fatalf("got %d bytes, want all %d", len(got), len(body))
	}
	if cc.closed != 1 {
		t.Errorf("body closed %d times, want 1", cc.closed)
	}
}

func TestDecompressBodyZstdHeaderOnPlainBodyKeepsAllBytes(t *testing.T) {
	body := digits(9000)
	resp, _ := encodedResponse("zstd", body)
	got := readAllAndClose(t, DecompressBody(resp))
	if !bytes.Equal(got, body) {
		t.Fatalf("got %d bytes, want all %d", len(got), len(body))
	}
}

func TestDecompressBodyInnerLayerMismatchKeepsOuterDecodedBytes(t *testing.T) {
	inner := digits(7000)
	resp, cc := encodedResponse("gzip, gzip", gzipOf(t, inner))
	got := readAllAndClose(t, DecompressBody(resp))
	if !bytes.Equal(got, inner) {
		t.Fatalf("got %d bytes, want the %d bytes decoded by the outer layer", len(got), len(inner))
	}
	if cc.closed != 1 {
		t.Errorf("body closed %d times, want 1", cc.closed)
	}
}

func TestDecompressBodyEmptyBodyWithEncodingHeader(t *testing.T) {
	for _, enc := range []string{"gzip", "deflate", "zstd", "br"} {
		resp, _ := encodedResponse(enc, nil)
		rc := DecompressBody(resp)
		got, _ := io.ReadAll(rc)
		if len(got) != 0 {
			t.Errorf("%s: empty body produced %d bytes", enc, len(got))
		}
		if err := rc.Close(); err != nil {
			t.Errorf("%s: close: %v", enc, err)
		}
	}
}

func TestDecompressBodyDecodesKnownEncodings(t *testing.T) {
	payload := digits(30000)
	cases := []struct {
		name string
		enc  string
		body []byte
	}{
		{"gzip", "gzip", gzipOf(t, payload)},
		{"x-gzip", "X-Gzip", gzipOf(t, payload)},
		{"zlib", "deflate", zlibOf(t, payload)},
		{"raw deflate", "deflate", rawDeflateOf(t, payload)},
		{"brotli", "br", brotliOf(t, payload)},
		{"zstd", "zstd", zstdOf(t, payload)},
		{"chain", "br, gzip", gzipOf(t, brotliOf(t, payload))},
		{"identity in chain", "identity, gzip", gzipOf(t, payload)},
		{"three layers", "zstd, deflate, gzip", gzipOf(t, zlibOf(t, zstdOf(t, payload)))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, cc := encodedResponse(c.enc, c.body)
			got := readAllAndClose(t, DecompressBody(resp))
			if !bytes.Equal(got, payload) {
				t.Fatalf("got %d bytes, want %d", len(got), len(payload))
			}
			if cc.closed != 1 {
				t.Errorf("body closed %d times, want 1", cc.closed)
			}
		})
	}
}

func TestDecompressBodyPassesThroughWithoutReading(t *testing.T) {
	if DecompressBody(nil) != nil {
		t.Error("nil response must give nil")
	}
	if DecompressBody(&http.Response{Header: http.Header{}}) != nil {
		t.Error("nil body must give nil")
	}
	for _, enc := range []string{"", "identity", "exotic-codec", "identity, identity"} {
		resp, cc := encodedResponse(enc, []byte("plain"))
		if rc := DecompressBody(resp); rc != io.ReadCloser(cc) {
			t.Errorf("encoding %q must return the body itself", enc)
		}
	}
	resp, cc := encodedResponse("gzip", []byte("plain"))
	resp.Uncompressed = true
	if rc := DecompressBody(resp); rc != io.ReadCloser(cc) {
		t.Error("an already decompressed response must return the body itself")
	}
}
