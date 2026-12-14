package textutil

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStripJSONCommentsEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"no comments", `{"a":1}`, `{"a":1}`},
		{"empty", "", ""},
		{"line comment", "{\n// note\n\"a\":1}", "{\n\n\"a\":1}"},
		{"line comment at eof", `{"a":1} // trailing`, `{"a":1} `},
		{"block comment", `{/* note */"a":1}`, `{"a":1}`},
		{"multiline block", "{\n/* a\nb */\n\"a\":1}", "{\n\n\"a\":1}"},
		{"unterminated block", `{"a":1 /* forever`, `{"a":1 `},
		{"unterminated line", `{"a":1 //`, `{"a":1 `},
		{"slashes inside string kept", `{"url":"http://x.com/a"}`, `{"url":"http://x.com/a"}`},
		{"block marker inside string kept", `{"s":"/* not a comment */"}`, `{"s":"/* not a comment */"}`},
		{"escaped quote then comment", `{"s":"a\"b"} // c`, `{"s":"a\"b"} `},
		{"escaped backslash before quote", `{"s":"a\\"} // c`, `{"s":"a\\"} `},
		{"double escaped backslash", `{"s":"a\\\\"} // c`, `{"s":"a\\\\"} `},
		{"lone slash kept", `{"a":1/2}`, `{"a":1/2}`},
		{"slash at end of input", `{"a":1}/`, `{"a":1}/`},
		{"comment between keys", `{"a":1,/*x*/"b":2}`, `{"a":1,"b":2}`},
		{"consecutive comments", `{}//a
//b`, `{}
`},
		{"block then line", `{/*a*/}//b`, `{}`},
		{"star not ending block", `{/* a * b */}`, `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StripJSONComments(tt.in); got != tt.want {
				t.Errorf("StripJSONComments(%q) =\n  %q\nwant\n  %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSanitizeBytesFastPath(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{"pure ascii", []byte("hello world"), "hello world"},
		{"ascii with newlines", []byte("a\nb\nc"), "a\nb\nc"},
		{"empty", nil, ""},
		{"tab triggers expansion", []byte("a\tb"), "a    b"},
		{"cr alone becomes newline", []byte("a\rb"), "a\nb"},
		{"crlf collapses to lf", []byte("a\r\nb"), "a\nb"},
		{"del stripped", []byte("a\x7Fb"), "ab"},
		{"nul stripped", []byte("a\x00b"), "ab"},
		{"valid utf-8 kept", []byte("héllo"), "héllo"},
		{"invalid utf-8 replaced", []byte{'a', 0xFF, 'b'}, "a�b"},
		{"zero width space stripped", []byte("a\u200Bb"), "ab"},
		{"zero width non-joiner stripped", []byte("a\u200Cb"), "ab"},
		{"left-to-right mark stripped", []byte("a\u200Eb"), "ab"},
		{"right-to-left mark stripped", []byte("a\u200Fb"), "ab"},
		{"word joiner stripped", []byte("a\u2060b"), "ab"},
		{"bidi isolates stripped", []byte("a\u2066b\u2067c\u2068d\u2069e"), "abcde"},
		{"bom stripped", []byte("a\uFEFFb"), "ab"},
		{"soft hyphen stripped", []byte("a\u00ADb"), "ab"},
		{"line separator becomes newline", []byte("a\u2028b"), "a\nb"},
		{"paragraph separator becomes newline", []byte("a\u2029b"), "a\nb"},
		{"c1 control stripped", []byte("a\u0085b"), "ab"},
		{"c1 high stripped", []byte("a\u009Fb"), "ab"},
		{"emoji kept", []byte("a\U0001F389b"), "a\U0001F389b"},
		{"cjk kept", []byte("日本語"), "日本語"},
		{"trailing cr", []byte("abc\r"), "abc\n"},
		{"lone continuation byte", []byte{0x80}, "�"},
		{"truncated multibyte", []byte{'a', 0xE2, 0x82}, "a��"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeBytes(tt.in); got != tt.want {
				t.Errorf("SanitizeBytes(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if got := SanitizeText(string(tt.in)); got != tt.want {
				t.Errorf("SanitizeText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSanitizeBytesTextParityOnBinaryCorpus(t *testing.T) {
	corpus := [][]byte{
		{},
		{0x00},
		{0xFF, 0xFE, 0xFD},
		{0xC2},
		{0xC2, 0xA0},
		{0xE2, 0x80},
		{0xE2, 0x80, 0xA8},
		{0xEF, 0xBB, 0xBF},
		{0xEF},
		[]byte("\r\n\r\n"),
		[]byte("\t\t\t"),
		bytes.Repeat([]byte{0x1B, '['}, 20),
	}
	x := uint32(0x5EED)
	for range 200 {
		n := int(x%64) + 1
		b := make([]byte, n)
		for i := range b {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			b[i] = byte(x)
		}
		corpus = append(corpus, b)
	}
	for i, in := range corpus {
		fromBytes := SanitizeBytes(in)
		fromText := SanitizeText(string(in))
		if fromBytes != fromText {
			t.Errorf("case %d (%x): SanitizeBytes = %q, SanitizeText = %q", i, in, fromBytes, fromText)
		}
		for _, r := range fromBytes {
			if r < 0x20 && r != '\n' {
				t.Errorf("case %d (%x): output retained control rune %#x", i, in, r)
			}
			if r >= 0x7F && r <= 0x9F {
				t.Errorf("case %d (%x): output retained C1 control %#x", i, in, r)
			}
		}
	}
}

func TestSanitizeBytes(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		expected string
	}{
		{
			name:     "clean ascii",
			input:    []byte("hello world"),
			expected: "hello world",
		},
		{
			name:     "valid utf8",
			input:    []byte("привет мир 😊"),
			expected: "привет мир 😊",
		},
		{
			name:     "invalid utf8 sequence",
			input:    []byte("hello\xffworld"),
			expected: "hello\ufffdworld",
		},
		{
			name:     "control chars removed",
			input:    []byte("hello\x01\x1fworld"),
			expected: "helloworld",
		},
		{
			name:     "tabs expanded",
			input:    []byte("hello\tworld"),
			expected: "hello    world",
		},
		{
			name:     "crlf normalized",
			input:    []byte("hello\r\nworld"),
			expected: "hello\nworld",
		},
		{
			name:     "cr normalized",
			input:    []byte("hello\rworld"),
			expected: "hello\nworld",
		},
		{
			name:     "special spaces normalized",
			input:    []byte("hello\u2028world\u2029"),
			expected: "hello\nworld\n",
		},
		{
			name:     "zero width chars removed",
			input:    []byte("hello\u200b\ufeffworld"),
			expected: "helloworld",
		},
		{
			name:     "del and above removed",
			input:    []byte("hello\x7f\x1fworld"),
			expected: "helloworld",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := SanitizeBytes(tc.input)
			if result != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, result)
			}
		})
	}
}

func TestSanitizeText(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "clean ascii",
			input:    "hello world",
			expected: "hello world",
		},
		{
			name:     "valid utf8",
			input:    "привет мир 😊",
			expected: "привет мир 😊",
		},
		{
			name:     "invalid utf8 sequence",
			input:    "hello\xffworld",
			expected: "hello\ufffdworld",
		},
		{
			name:     "control chars removed",
			input:    "hello\x01\x1fworld",
			expected: "helloworld",
		},
		{
			name:     "tabs expanded",
			input:    "hello\tworld",
			expected: "hello    world",
		},
		{
			name:     "crlf normalized",
			input:    "hello\r\nworld",
			expected: "hello\nworld",
		},
		{
			name:     "cr normalized",
			input:    "hello\rworld",
			expected: "hello\nworld",
		},
		{
			name:     "special spaces normalized",
			input:    "hello\u2028world\u2029",
			expected: "hello\nworld\n",
		},
		{
			name:     "zero width chars removed",
			input:    "hello\u200b\ufeffworld",
			expected: "helloworld",
		},
		{
			name:     "del and above removed",
			input:    "hello\x7f\x9fworld",
			expected: "hello\ufffdworld",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := SanitizeText(tc.input)
			if result != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, result)
			}
		})
	}
}

func TestStripJSONComments(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "no comments",
			input:    `{"key": "value"}`,
			expected: `{"key": "value"}`,
		},
		{
			name:     "line comment at end",
			input:    `{"key": "value"} // comment`,
			expected: `{"key": "value"} `,
		},
		{
			name:     "line comment in middle",
			input:    "{\n  // comment\n  \"key\": \"value\"\n}",
			expected: "{\n  \n  \"key\": \"value\"\n}",
		},
		{
			name:     "comment inside string",
			input:    `{"key": "http://example.com"}`,
			expected: `{"key": "http://example.com"}`,
		},
		{
			name:     "escaped quote in string",
			input:    `{"key": "http://example.com\" // not comment"}`,
			expected: `{"key": "http://example.com\" // not comment"}`,
		},
		{
			name:     "escaped backslash before quote",
			input:    `{"key": "http://example.com\\" // comment}`,
			expected: `{"key": "http://example.com\\" `,
		},
		{
			name:     "multiple comments",
			input:    `// c1` + "\n" + `{"a": 1} // c2` + "\n" + `// c3`,
			expected: "\n" + `{"a": 1} ` + "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := StripJSONComments(tc.input)
			if result != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, result)
			}
		})
	}
}

func TestSanitizeBytesUnicode(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		expected string
	}{
		{
			name:     "russian text preserved",
			input:    []byte("Привет, как дела?"),
			expected: "Привет, как дела?",
		},
		{
			name:     "single emoji preserved",
			input:    []byte("Hello 🚀"),
			expected: "Hello 🚀",
		},
		{
			name:     "multiple emoji",
			input:    []byte("🔥 💯 ✨"),
			expected: "🔥 💯 ✨",
		},
		{
			name:     "zwj family emoji",
			input:    []byte("👨‍👩‍👧‍👦"),
			expected: "👨‍👩‍👧‍👦",
		},
		{
			name:     "regional indicator flag",
			input:    []byte("🇷🇺 🇺🇸"),
			expected: "🇷🇺 🇺🇸",
		},
		{
			name:     "skin tone modifier",
			input:    []byte("👍🏼"),
			expected: "👍🏼",
		},
		{
			name:     "chinese text",
			input:    []byte("你好世界"),
			expected: "你好世界",
		},
		{
			name:     "japanese mixed",
			input:    []byte("こんにちは漢字カタカナ"),
			expected: "こんにちは漢字カタカナ",
		},
		{
			name:     "korean",
			input:    []byte("안녕하세요"),
			expected: "안녕하세요",
		},
		{
			name:     "arabic rtl",
			input:    []byte("مرحبا بالعالم"),
			expected: "مرحبا بالعالم",
		},
		{
			name:     "combining diacritics",
			input:    []byte("é (é via combining)"),
			expected: "é (é via combining)",
		},
		{
			name:     "mathematical bold",
			input:    []byte("𝐇𝐞𝐥𝐥𝐨"),
			expected: "𝐇𝐞𝐥𝐥𝐨",
		},
		{
			name:     "truncated rune at end",
			input:    []byte("hello\xc3"),
			expected: "hello�",
		},
		{
			name:     "truncated rune mid",
			input:    []byte("hello\xc3world"),
			expected: "hello�world",
		},
		{
			name:     "lone continuation byte",
			input:    []byte("hello\x80world"),
			expected: "hello�world",
		},
		{
			name:     "overlong encoding rejected",
			input:    []byte("\xc0\x80"),
			expected: "��",
		},
		{
			name:     "BOM at start",
			input:    []byte("\xef\xbb\xbfhello"),
			expected: "hello",
		},
		{
			name:     "russian with control chars",
			input:    []byte("Привет\x01мир"),
			expected: "Приветмир",
		},
		{
			name:     "emoji with embedded control",
			input:    []byte("🚀\x01end"),
			expected: "🚀end",
		},
		{
			name:     "empty input",
			input:    []byte(""),
			expected: "",
		},
		{
			name:     "nil input",
			input:    nil,
			expected: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := SanitizeBytes(tc.input)
			if result != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, result)
			}
			if !utf8.ValidString(result) {
				t.Errorf("output is not valid UTF-8: %q", result)
			}
		})
	}
}

func TestSanitizeTextUnicode(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "russian text preserved",
			input:    "Здравствуй, мир!",
			expected: "Здравствуй, мир!",
		},
		{
			name:     "emoji preserved",
			input:    "Hello 🌍",
			expected: "Hello 🌍",
		},
		{
			name:     "zwj family preserved",
			input:    "👨‍👨‍👦",
			expected: "👨‍👨‍👦",
		},
		{
			name:     "skin tones",
			input:    "👋🏻 👋🏼 👋🏽 👋🏾 👋🏿",
			expected: "👋🏻 👋🏼 👋🏽 👋🏾 👋🏿",
		},
		{
			name:     "cjk preserved",
			input:    "中文日本語한국어",
			expected: "中文日本語한국어",
		},
		{
			name:     "mixed scripts and emoji",
			input:    "Hello мир 🚀 你好",
			expected: "Hello мир 🚀 你好",
		},
		{
			name:     "line separator becomes newline",
			input:    "a b",
			expected: "a\nb",
		},
		{
			name:     "paragraph separator becomes newline",
			input:    "a b",
			expected: "a\nb",
		},
		{
			name:     "tab expanded",
			input:    "a\tб",
			expected: "a    б",
		},
		{
			name:     "BOM stripped from middle too",
			input:    "abc\ufeffdef",
			expected: "abcdef",
		},
		{
			name:     "non-breaking space preserved",
			input:    "a b",
			expected: "a b",
		},
		{
			name:     "soft hyphen removed",
			input:    "abc­def",
			expected: "abcdef",
		},
		{
			name:     "russian with CRLF",
			input:    "строка1\r\nстрока2",
			expected: "строка1\nстрока2",
		},
		{
			name:     "emoji with newline",
			input:    "🚀\n🔥",
			expected: "🚀\n🔥",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := SanitizeText(tc.input)
			if result != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, result)
			}
			if !utf8.ValidString(result) {
				t.Errorf("output is not valid UTF-8: %q", result)
			}
		})
	}
}

func TestSanitizeBytesAndTextAgree(t *testing.T) {
	cases := []string{
		"Hello world",
		"Привет",
		"🚀 emoji",
		"漢字テスト",
		"Mixed: ASCII + кириллица + 🇷🇺",
		"line1\nline2",
		"with\ttab",
		"control\x01char",
		"DEL\x7fchar",
	}
	for _, s := range cases {
		t.Run(s, func(t *testing.T) {
			byteResult := SanitizeBytes([]byte(s))
			textResult := SanitizeText(s)
			if byteResult != textResult {
				t.Errorf("SanitizeBytes(%q)=%q vs SanitizeText(%q)=%q", s, byteResult, s, textResult)
			}
		})
	}
}

func TestStripJSONCommentsUnicode(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "russian in string",
			input:    `{"key": "Привет"}`,
			expected: `{"key": "Привет"}`,
		},
		{
			name:     "emoji in string",
			input:    `{"reaction": "🔥"}`,
			expected: `{"reaction": "🔥"}`,
		},
		{
			name:     "comment with russian",
			input:    `{"a": 1} // комментарий`,
			expected: `{"a": 1} `,
		},
		{
			name:     "block comment with emoji",
			input:    `{"a": 1} /* 🔥 */`,
			expected: `{"a": 1} `,
		},
		{
			name:     "// inside russian-containing string",
			input:    `{"url": "Привет//мир"}`,
			expected: `{"url": "Привет//мир"}`,
		},
		{
			name:     "unicode quote escape",
			input:    `{"emoji": "🚀"test"}`,
			expected: `{"emoji": "🚀"test"}`,
		},
		{
			name:     "empty json",
			input:    `{}`,
			expected: `{}`,
		},
		{
			name:     "only comment",
			input:    `// just a comment`,
			expected: ``,
		},
		{
			name:     "unterminated block comment",
			input:    `{"a": 1} /* not closed`,
			expected: `{"a": 1} `,
		},
		{
			name:     "unterminated string preserves rest",
			input:    `{"unclosed: "value"} // comment`,
			expected: `{"unclosed: "value"} // comment`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := StripJSONComments(tc.input)
			if result != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, result)
			}
		})
	}
}

func TestStripJSONCommentsPreservesContentLength(t *testing.T) {
	in := `{"data": ` + strings.Repeat("x", 1000) + `}`
	out := StripJSONComments(in)
	if out != in {
		t.Errorf("input without comments should pass through unchanged")
	}
}
