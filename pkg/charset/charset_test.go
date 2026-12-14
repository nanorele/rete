package charset

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf16"

	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

func TestCharsetFromContentType(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"text/html", ""},
		{"text/html; charset=UTF-8", "utf-8"},
		{"text/html; charset=Windows-1251", "windows-1251"},
		{"application/json; charset=us-ascii", "us-ascii"},
		{"text/plain;charset=\"ISO-8859-1\"", "iso-8859-1"},
		{"not a media type", ""},
	}
	for _, c := range cases {
		got := CharsetFromContentType(c.in)
		if got != c.want {
			t.Errorf("CharsetFromContentType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDecodeBody_UTF8Passthrough(t *testing.T) {
	in := []byte("Привет, мир — hello 🌍")
	out := DecodeBody(in, "text/plain; charset=utf-8")
	if !bytes.Equal(out, in) {
		t.Errorf("utf-8 should pass through unchanged")
	}
	out = DecodeBody(in, "text/plain")
	if !bytes.Equal(out, in) {
		t.Errorf("no charset should pass through unchanged")
	}
}

func TestDecodeBody_Windows1251Cyrillic(t *testing.T) {

	in := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	out := DecodeBody(in, "text/plain; charset=windows-1251")
	if string(out) != "Привет" {
		t.Errorf("windows-1251 decode: got %q want %q", out, "Привет")
	}
}

func TestDecodeBody_KOI8R(t *testing.T) {

	in := []byte{0xD4, 0xC5, 0xD3, 0xD4}
	out := DecodeBody(in, "text/plain; charset=koi8-r")
	if string(out) != "тест" {
		t.Errorf("koi8-r decode: got %q want %q", out, "тест")
	}
}

func TestDecodeBody_Latin1(t *testing.T) {

	in := []byte{0x63, 0x61, 0x66, 0xE9}
	out := DecodeBody(in, "text/plain; charset=iso-8859-1")
	if string(out) != "café" {
		t.Errorf("iso-8859-1 decode: got %q want %q", out, "café")
	}
}

func TestDecodeBody_ShiftJIS(t *testing.T) {

	in := []byte{0x82, 0xA0}
	out := DecodeBody(in, "text/html; charset=Shift_JIS")
	if string(out) != "あ" {
		t.Errorf("shift_jis decode: got %q want %q", out, "あ")
	}
}

func TestDecodeBody_UnknownCharset(t *testing.T) {
	in := []byte("plain bytes")
	out := DecodeBody(in, "text/plain; charset=made-up-encoding-xyz")
	if !bytes.Equal(out, in) {
		t.Errorf("unknown charset should leave bytes untouched")
	}
}

func TestSniffCharsetHTML_MetaCharset(t *testing.T) {
	html := []byte(`<!DOCTYPE html><html><head><meta charset="windows-1251"><title>x</title></head>`)
	got := SniffCharsetHTML(html)
	if got != "windows-1251" {
		t.Errorf("sniff <meta charset>: got %q", got)
	}
}

func TestSniffCharsetHTML_MetaHttpEquiv(t *testing.T) {
	html := []byte(`<html><head><meta http-equiv="Content-Type" content="text/html; charset=koi8-r"></head>`)
	got := SniffCharsetHTML(html)
	if got != "koi8-r" {
		t.Errorf("sniff <meta http-equiv>: got %q", got)
	}
}

func TestSniffCharsetHTML_None(t *testing.T) {
	html := []byte(`<html><head><title>nope</title></head><body>x</body></html>`)
	got := SniffCharsetHTML(html)
	if got != "" {
		t.Errorf("expected empty sniff, got %q", got)
	}
}

func TestDecodeBody_HTMLMetaFallback(t *testing.T) {

	cp1251 := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	html := append([]byte(`<html><head><meta charset="windows-1251"></head><body>`), cp1251...)
	html = append(html, []byte(`</body></html>`)...)
	out := DecodeBody(html, "text/html")
	if !bytes.Contains(out, []byte("Привет")) {
		t.Errorf("html meta fallback didn't decode cyrillic; out=%q", out)
	}
}

func TestDecodeBody_UTF16LE_BOM(t *testing.T) {

	in := []byte{0xFF, 0xFE, 'H', 0x00, 'i', 0x00}
	out := DecodeBody(in, "text/plain; charset=utf-16")
	if string(out) != "Hi" {
		t.Errorf("utf-16 BOM decode: got %q want %q", out, "Hi")
	}
}

func TestSniffCharsetBOM(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"utf-8 BOM", []byte{0xEF, 0xBB, 0xBF, 'x'}, "utf-8"},
		{"utf-16le BOM", []byte{0xFF, 0xFE, 'x', 0x00}, "utf-16le"},
		{"utf-16be BOM", []byte{0xFE, 0xFF, 0x00, 'x'}, "utf-16be"},
		{"utf-32le BOM", []byte{0xFF, 0xFE, 0x00, 0x00}, "utf-32le"},
		{"utf-32be BOM", []byte{0x00, 0x00, 0xFE, 0xFF}, "utf-32be"},
		{"no BOM", []byte("hello"), ""},
		{"too short", []byte{0xFF}, ""},
	}
	for _, c := range cases {
		got := SniffCharsetBOM(c.in)
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSniffCharsetXML(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"double-quoted", `<?xml version="1.0" encoding="windows-1251"?><root/>`, "windows-1251"},
		{"single-quoted", `<?xml version='1.0' encoding='ISO-8859-1'?>`, "iso-8859-1"},
		{"no encoding attr", `<?xml version="1.0"?>`, ""},
		{"not xml", `<html><head>`, ""},
		{"empty", ``, ""},
		{"no closing", `<?xml version="1.0" encoding="utf-8"`, ""},
	}
	for _, c := range cases {
		got := SniffCharsetXML([]byte(c.in))
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDecodeBody_BOMSniff_UTF16LE(t *testing.T) {

	in := []byte{0xFF, 0xFE, 'o', 0x00, 'k', 0x00}
	out := DecodeBody(in, "text/plain")
	if string(out) != "ok" {
		t.Errorf("got %q want %q", out, "ok")
	}
}

func TestDecodeBody_BOMSniff_UTF8(t *testing.T) {

	in := []byte("\xEF\xBB\xBFhello")
	out := DecodeBody(in, "text/plain")
	if string(out) != "hello" {
		t.Errorf("utf-8 BOM not stripped: got %q", out)
	}
}

func TestDecodeBody_XMLDeclSniff(t *testing.T) {

	cp1251 := []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}
	doc := append([]byte(`<?xml version="1.0" encoding="windows-1251"?><root>`), cp1251...)
	doc = append(doc, []byte(`</root>`)...)
	out := DecodeBody(doc, "application/xml")
	if !bytes.Contains(out, []byte("Привет")) {
		t.Errorf("xml decl sniff didn't decode cyrillic; out=%q", out)
	}
}

func TestCharsetDecoder(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		wantNil     bool
	}{
		{"empty", "", true},
		{"utf-8 needs no decoder", "text/html; charset=utf-8", true},
		{"utf8 alias", "text/plain; charset=utf8", true},
		{"us-ascii", "text/plain; charset=us-ascii", true},
		{"ascii alias", "text/plain; charset=ascii", true},
		{"no charset param", "text/html", true},
		{"unknown charset", "text/html; charset=definitely-not-a-charset", true},
		{"utf-8 alias via html index", "text/plain; charset=unicode-1-1-utf-8", true},
		{"utf-8 alias csutf8", "text/plain; charset=csutf8", true},
		{"malformed content type", "text/html;;;charset=", true},
		{"latin1", "text/html; charset=iso-8859-1", false},
		{"windows-1251", "text/html; charset=windows-1251", false},
		{"shift_jis", "text/html; charset=shift_jis", false},
		{"koi8-r", "text/plain; charset=koi8-r", false},
		{"utf-16", "text/plain; charset=utf-16", false},
		{"utf-16le", "text/plain; charset=utf-16le", false},
		{"utf-16be", "text/plain; charset=utf-16be", false},
		{"uppercase charset", "text/html; charset=WINDOWS-1252", false},
		{"quoted charset", `text/html; charset="iso-8859-2"`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dec := CharsetDecoder(tt.contentType)
			if (dec == nil) != tt.wantNil {
				t.Fatalf("CharsetDecoder(%q) nil = %v, want nil = %v", tt.contentType, dec == nil, tt.wantNil)
			}
		})
	}
}

func TestCharsetDecoderDecodesCorrectly(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		in          []byte
		want        string
	}{
		{"latin1", "text/plain; charset=iso-8859-1", []byte{0xE9, 0xE8}, "éè"},
		{"windows-1251", "text/plain; charset=windows-1251", []byte{0xCF, 0xF0}, "Пр"},
		{"koi8-r", "text/plain; charset=koi8-r", []byte{0xF0, 0xD2}, "Пр"},
		{"utf-16le", "text/plain; charset=utf-16le", []byte{0x41, 0x00, 0x42, 0x00}, "AB"},
		{"utf-16be", "text/plain; charset=utf-16be", []byte{0x00, 0x41, 0x00, 0x42}, "AB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dec := CharsetDecoder(tt.contentType)
			if dec == nil {
				t.Fatal("expected a decoder")
			}
			got, _, err := transform.Bytes(dec, tt.in)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("decoded %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCharsetDecoderForBody(t *testing.T) {
	tests := []struct {
		name        string
		probe       []byte
		contentType string
		wantNil     bool
	}{
		{"content-type wins", []byte("<?xml version=\"1.0\" encoding=\"utf-8\"?>"),
			"text/xml; charset=windows-1251", false},
		{"utf-8 content type", nil, "text/plain; charset=utf-8", true},
		{"bom sniffed utf-16le", []byte{0xFF, 0xFE, 0x41, 0x00}, "", false},
		{"bom sniffed utf-16be", []byte{0xFE, 0xFF, 0x00, 0x41}, "", false},
		{"bom sniffed utf-8 needs no decoder", []byte{0xEF, 0xBB, 0xBF, 'h'}, "", true},
		{"xml decl sniffed", []byte(`<?xml version="1.0" encoding="windows-1251"?><a/>`), "text/xml", false},
		{"xml decl utf-8 needs no decoder", []byte(`<?xml version="1.0" encoding="utf-8"?><a/>`), "text/xml", true},
		{"html meta sniffed", []byte(`<html><meta charset="iso-8859-2"></html>`), "text/html", false},
		{"html meta ignored for non-html type", []byte(`<html><meta charset="iso-8859-2"></html>`), "text/plain", true},
		{"nothing to sniff", []byte("plain ascii body"), "text/plain", true},
		{"empty probe", nil, "", true},
		{"unknown sniffed charset", []byte(`<?xml version="1.0" encoding="bogus-999"?>`), "text/xml", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dec := CharsetDecoderForBody(tt.probe, tt.contentType)
			if (dec == nil) != tt.wantNil {
				t.Fatalf("nil = %v, want nil = %v", dec == nil, tt.wantNil)
			}
		})
	}
}

func TestCharsetDecoderForBodyMatchesDecodeBody(t *testing.T) {
	tests := []struct {
		name        string
		body        []byte
		contentType string
	}{
		{"latin1 declared", []byte{0xE9, 0xE8, 'a'}, "text/plain; charset=iso-8859-1"},
		{"windows-1251 declared", []byte{0xCF, 0xF0}, "text/html; charset=windows-1251"},
		{"xml sniffed", []byte(`<?xml version="1.0" encoding="windows-1251"?>` + "\xCF\xF0"), "text/xml"},
		{"html sniffed", []byte(`<meta charset="iso-8859-1">` + "\xE9"), "text/html"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dec := CharsetDecoderForBody(tt.body, tt.contentType)
			if dec == nil {
				t.Fatal("expected a decoder")
			}
			streamed, _, err := transform.Bytes(dec, tt.body)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			whole := DecodeBody(tt.body, tt.contentType)
			if !bytes.Equal(bytes.TrimPrefix(streamed, []byte{0xEF, 0xBB, 0xBF}), whole) {
				t.Errorf("streamed decode %q != DecodeBody %q", streamed, whole)
			}
		})
	}
}

func TestIsHTMLContentType(t *testing.T) {
	tests := []struct {
		ct   string
		want bool
	}{
		{"", false},
		{"text/html", true},
		{"TEXT/HTML", true},
		{"text/html; charset=utf-8", true},
		{"application/xhtml+xml", true},
		{"application/xhtml+xml; charset=utf-8", true},
		{"text/plain", false},
		{"text/xml", false},
		{"application/json", false},
		{"application/xml", false},
		{"not a media type at all ///", false},
		{"text/html; charset", false},
		{"  text/html  ", true},
	}
	for _, tt := range tests {
		if got := isHTMLContentType(tt.ct); got != tt.want {
			t.Errorf("isHTMLContentType(%q) = %v, want %v", tt.ct, got, tt.want)
		}
	}
}

func TestSniffCharsetXMLEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"too short", "<?xml", ""},
		{"not a declaration", "<html>", ""},
		{"missing question mark", "<xml version='1.0'?>", ""},
		{"no closing", `<?xml version="1.0" encoding="utf-8"`, ""},
		{"no encoding attr", `<?xml version="1.0"?>`, ""},
		{"encoding without equals", `<?xml version="1.0" encoding "utf-8"?>`, ""},
		{"encoding without quotes", `<?xml version="1.0" encoding=utf-8?>`, ""},
		{"encoding value missing", `<?xml v="1" encoding=  ?>`, ""},
		{"encoding is last token", `<?xml v="1" encoding?>`, ""},
		{"unterminated quote", `<?xml version="1.0" encoding="utf-8?>`, ""},
		{"double quotes", `<?xml version="1.0" encoding="windows-1251"?>`, "windows-1251"},
		{"single quotes", `<?xml version='1.0' encoding='koi8-r'?>`, "koi8-r"},
		{"spaces around equals", `<?xml version="1.0" encoding = "utf-8"?>`, "utf-8"},
		{"tabs around equals", "<?xml version=\"1.0\" encoding\t=\t\"utf-8\"?>", "utf-8"},
		{"uppercase lowered", `<?XML VERSION="1.0" ENCODING="UTF-8"?>`, "utf-8"},
		{"encoding after 256 byte window", `<?xml ` + strings.Repeat(" ", 300) + `encoding="utf-8"?>`, ""},
		{"declaration then content", `<?xml version="1.0" encoding="euc-jp"?><doc>hello</doc>`, "euc-jp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SniffCharsetXML([]byte(tt.in)); got != tt.want {
				t.Errorf("SniffCharsetXML(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSniffCharsetHTMLEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"no meta", "<html><body>hi</body></html>", ""},
		{"meta charset double quoted", `<meta charset="iso-8859-1">`, "iso-8859-1"},
		{"meta charset single quoted", `<meta charset='iso-8859-1'>`, "iso-8859-1"},
		{"meta charset unquoted", `<meta charset=iso-8859-1>`, "iso-8859-1"},
		{"meta charset with spaces", `<meta charset = "iso-8859-1">`, "iso-8859-1"},
		{"http-equiv form", `<meta http-equiv="Content-Type" content="text/html; charset=shift_jis">`, "shift_jis"},
		{"self closing", `<meta charset="utf-8"/>`, "utf-8"},
		{"uppercase", `<META CHARSET="UTF-8">`, "utf-8"},
		{"first meta has no charset", `<meta name="viewport" content="x"><meta charset="koi8-r">`, "koi8-r"},
		{"two metas neither has charset", `<meta name="a"><meta name="b">`, ""},
		{"meta without closing bracket", `<meta charset="utf-8"`, ""},
		{"charset at very end of tag", `<meta content="text/html;charset=big5">`, "big5"},
		{"beyond 4096 window", strings.Repeat(" ", 4100) + `<meta charset="utf-8">`, ""},
		{"just inside 4096 window", strings.Repeat(" ", 4000) + `<meta charset="utf-8">`, "utf-8"},
		{"meta charset empty value", `<meta charset="">`, ""},
		{"falls through malformed charset attr to next meta", `<meta charsetx><meta charset="utf-8">`, "utf-8"},
		{"malformed charset attr alone", `<meta charsetx>`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SniffCharsetHTML([]byte(tt.in)); got != tt.want {
				t.Errorf("SniffCharsetHTML(%q) = %q, want %q", truncate(tt.in), got, tt.want)
			}
		})
	}
}

func truncate(s string) string {
	if len(s) > 60 {
		return s[:60] + "..."
	}
	return s
}

func TestSniffCharsetPrecedence(t *testing.T) {
	tests := []struct {
		name        string
		data        []byte
		contentType string
		want        string
	}{
		{
			name:        "bom beats xml declaration",
			data:        append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<?xml version="1.0" encoding="windows-1251"?>`)...),
			contentType: "text/xml",
			want:        "utf-8",
		},
		{
			name:        "xml declaration beats html meta",
			data:        []byte(`<?xml version="1.0" encoding="koi8-r"?><meta charset="utf-8">`),
			contentType: "text/html",
			want:        "koi8-r",
		},
		{
			name:        "html meta only for html content types",
			data:        []byte(`<meta charset="koi8-r">`),
			contentType: "text/plain",
			want:        "",
		},
		{
			name:        "html meta used for xhtml",
			data:        []byte(`<meta charset="koi8-r">`),
			contentType: "application/xhtml+xml",
			want:        "koi8-r",
		},
		{
			name:        "nothing found",
			data:        []byte("just some text"),
			contentType: "text/html",
			want:        "",
		},
		{
			name:        "utf-32be bom",
			data:        []byte{0x00, 0x00, 0xFE, 0xFF, 'a'},
			contentType: "",
			want:        "utf-32be",
		},
		{
			name:        "utf-32le bom takes priority over utf-16le prefix",
			data:        []byte{0xFF, 0xFE, 0x00, 0x00, 'a'},
			contentType: "",
			want:        "utf-32le",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SniffCharset(tt.data, tt.contentType); got != tt.want {
				t.Errorf("SniffCharset = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDecodeBodyIdempotentForASCII(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
	}{
		{"no content type", ""},
		{"plain", "text/plain"},
		{"utf-8", "text/plain; charset=utf-8"},
		{"unknown charset", "text/plain; charset=nonsense-42"},
		{"malformed", "!!!"},
	}
	body := []byte("plain ascii stays untouched")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DecodeBody(body, tt.contentType)
			if !bytes.Equal(got, body) {
				t.Errorf("DecodeBody = %q, want %q", got, body)
			}
		})
	}
}

func TestDecodeBodyEmptyInput(t *testing.T) {
	for _, ct := range []string{"", "text/html", "text/html; charset=windows-1251", "text/plain; charset=utf-16le"} {
		if got := DecodeBody(nil, ct); len(got) != 0 {
			t.Errorf("DecodeBody(nil, %q) = %q, want empty", ct, got)
		}
	}
}

func TestDecodeBodyStripsUTF8BOMOnce(t *testing.T) {
	in := append([]byte{0xEF, 0xBB, 0xBF, 0xEF, 0xBB, 0xBF}, []byte("hi")...)
	got := DecodeBody(in, "")
	want := append([]byte{0xEF, 0xBB, 0xBF}, []byte("hi")...)
	if !bytes.Equal(got, want) {
		t.Errorf("DecodeBody = %q, want exactly one BOM stripped (%q)", got, want)
	}
}

func TestCharsetFromContentTypeEdgeCases(t *testing.T) {
	tests := []struct {
		ct   string
		want string
	}{
		{"", ""},
		{"text/html", ""},
		{"text/html; charset=UTF-8", "utf-8"},
		{`text/html; charset="UTF-8"`, "utf-8"},
		{"text/html; charset=  utf-8  ", "utf-8"},
		{"text/html; CHARSET=utf-8", "utf-8"},
		{"garbage///", ""},
		{"text/html; charset=", ""},
		{"text/html; boundary=x; charset=latin1", "latin1"},
	}
	for _, tt := range tests {
		if got := CharsetFromContentType(tt.ct); got != tt.want {
			t.Errorf("CharsetFromContentType(%q) = %q, want %q", tt.ct, got, tt.want)
		}
	}
}

func utf16Bytes(s string, bigEndian bool) []byte {
	var out []byte
	for _, u := range utf16.Encode([]rune(s)) {
		if bigEndian {
			out = append(out, byte(u>>8), byte(u))
		} else {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	return out
}

func utf32Bytes(s string, bigEndian bool) []byte {
	var out []byte
	for _, r := range s {
		if bigEndian {
			out = append(out, byte(r>>24), byte(r>>16), byte(r>>8), byte(r))
		} else {
			out = append(out, byte(r), byte(r>>8), byte(r>>16), byte(r>>24))
		}
	}
	return out
}

func TestDecodeBodyBOMOverridesHeaderCharset(t *testing.T) {
	const text = "Привет, мир"
	cases := []struct {
		name        string
		contentType string
		body        []byte
	}{
		{"utf-8 bom under latin1 header", "text/plain; charset=iso-8859-1", append([]byte{0xEF, 0xBB, 0xBF}, text...)},
		{"utf-8 bom under windows-1251 header", "text/html; charset=windows-1251", append([]byte{0xEF, 0xBB, 0xBF}, text...)},
		{"utf-16le bom under utf-8 header", "text/plain; charset=utf-8", append([]byte{0xFF, 0xFE}, utf16Bytes(text, false)...)},
		{"utf-16be bom under latin1 header", "text/plain; charset=iso-8859-1", append([]byte{0xFE, 0xFF}, utf16Bytes(text, true)...)},
		{"utf-16le bom under utf-16be header", "text/plain; charset=utf-16be", append([]byte{0xFF, 0xFE}, utf16Bytes(text, false)...)},
		{"utf-16le bom under utf-16le header", "text/plain; charset=utf-16le", append([]byte{0xFF, 0xFE}, utf16Bytes(text, false)...)},
	}
	for _, c := range cases {
		if got := string(DecodeBody(c.body, c.contentType)); got != text {
			t.Errorf("%s: DecodeBody = %q, want %q", c.name, got, text)
		}
	}
	latin := []byte{0xE9, 0xE8}
	if got := string(DecodeBody(latin, "text/plain; charset=iso-8859-1")); got != "éè" {
		t.Errorf("a body without a BOM must still follow the header, got %q", got)
	}
}

func TestDecodeBodyUTF32LEWithBOM(t *testing.T) {
	const text = "hi, Привет 😀"
	le := append([]byte{0xFF, 0xFE, 0x00, 0x00}, utf32Bytes(text, false)...)
	be := append([]byte{0x00, 0x00, 0xFE, 0xFF}, utf32Bytes(text, true)...)
	cases := []struct {
		name        string
		contentType string
		body        []byte
	}{
		{"le bom, no header charset", "text/plain", le},
		{"be bom, no header charset", "text/plain", be},
		{"le bom under utf-8 header", "text/plain; charset=utf-8", le},
		{"header utf-32le without bom", "text/plain; charset=utf-32le", utf32Bytes(text, false)},
		{"header utf-32be without bom", "text/plain; charset=UTF-32BE", utf32Bytes(text, true)},
		{"header utf-32 with be bom", "text/plain; charset=utf-32", be},
		{"header utf-32 without bom is big endian", "text/plain; charset=utf-32", utf32Bytes(text, true)},
	}
	for _, c := range cases {
		if got := string(DecodeBody(c.body, c.contentType)); got != text {
			t.Errorf("%s: DecodeBody = %q, want %q", c.name, got, text)
		}
	}
}

func TestCharsetDecoderForBodyStripsUTF16BOM(t *testing.T) {
	const text = "AB Привет"
	probes := map[string][]byte{
		"utf-16le": append([]byte{0xFF, 0xFE}, utf16Bytes(text, false)...),
		"utf-16be": append([]byte{0xFE, 0xFF}, utf16Bytes(text, true)...),
		"utf-32le": append([]byte{0xFF, 0xFE, 0x00, 0x00}, utf32Bytes(text, false)...),
		"utf-32be": append([]byte{0x00, 0x00, 0xFE, 0xFF}, utf32Bytes(text, true)...),
	}
	for name, probe := range probes {
		dec := CharsetDecoderForBody(probe, "text/plain")
		if dec == nil {
			t.Errorf("%s: expected a decoder", name)
			continue
		}
		got, err := dec.Bytes(probe)
		if err != nil || string(got) != text {
			t.Errorf("%s: streamed decode = %q, %v; want %q without a leading U+FEFF", name, got, err, text)
		}
	}
	bomWins := append([]byte{0xFF, 0xFE}, utf16Bytes(text, false)...)
	dec := CharsetDecoderForBody(bomWins, "text/plain; charset=windows-1251")
	if dec == nil {
		t.Fatal("expected a decoder")
	}
	if got, _ := dec.Bytes(bomWins); string(got) != text {
		t.Errorf("BOM must win over the header in CharsetDecoderForBody, got %q", got)
	}
}

func decodeInChunks(t *testing.T, dec *encoding.Decoder, body []byte, chunk int) string {
	t.Helper()
	var src io.Reader = bytes.NewReader(body)
	if chunk > 0 {
		src = iotest.OneByteReader(src)
	}
	out, err := io.ReadAll(transform.NewReader(src, dec))
	if err != nil {
		t.Fatalf("stream decode: %v", err)
	}
	return string(out)
}

func TestCharsetDecoderGivesBOMPriorityOverHeaderCharset(t *testing.T) {
	const text = "Привет"
	cases := []struct {
		name        string
		contentType string
		body        []byte
		want        string
	}{
		{"utf-8 bom under latin1", "text/plain; charset=iso-8859-1", append([]byte{0xEF, 0xBB, 0xBF}, text...), text},
		{"utf-16le bom under latin1", "text/plain; charset=iso-8859-1", append([]byte{0xFF, 0xFE}, utf16Bytes(text, false)...), text},
		{"utf-16be bom under windows-1251", "text/plain; charset=windows-1251", append([]byte{0xFE, 0xFF}, utf16Bytes(text, true)...), text},
		{"utf-32le bom under latin1", "text/plain; charset=iso-8859-1", append([]byte{0xFF, 0xFE, 0x00, 0x00}, utf32Bytes(text, false)...), text},
		{"utf-16le bom under utf-16le", "text/plain; charset=utf-16le", append([]byte{0xFF, 0xFE}, utf16Bytes(text, false)...), text},
		{"no bom follows header", "text/plain; charset=windows-1251", []byte{0xCF, 0xF0}, "Пр"},
		{"one byte body", "text/plain; charset=iso-8859-1", []byte{0xE9}, "é"},
		{"bom-like prefix that is not a bom", "text/plain; charset=iso-8859-1", []byte{0xEF, 0xBB, 0x41}, "ï»A"},
		{"empty body", "text/plain; charset=iso-8859-1", nil, ""},
	}
	for _, c := range cases {
		for _, chunk := range []int{0, 1} {
			dec := CharsetDecoder(c.contentType)
			if dec == nil {
				t.Fatalf("%s: expected a decoder", c.name)
			}
			if got := decodeInChunks(t, dec, c.body, chunk); got != c.want {
				t.Errorf("%s (one-byte reads: %v): got %q, want %q", c.name, chunk == 1, got, c.want)
			}
			whole, err := CharsetDecoder(c.contentType).Bytes(c.body)
			if err != nil || string(whole) != c.want {
				t.Errorf("%s: Bytes = %q, %v; want %q", c.name, whole, err, c.want)
			}
		}
	}
	dec := CharsetDecoder("text/plain; charset=iso-8859-1")
	first, _ := dec.Bytes(append([]byte{0xEF, 0xBB, 0xBF}, text...))
	dec.Reset()
	second, _ := dec.Bytes([]byte{0xE9})
	if string(first) != text || string(second) != "é" {
		t.Errorf("after Reset the decoder must sniff again: %q then %q", first, second)
	}
}
