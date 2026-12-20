package jsontable

import (
	"errors"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	ok := []string{
		`{}`, `[]`, `"x"`, `0`, `-1.5e+3`, `true`, `false`, `null`,
		`{"a":[1,2,{"b":null}],"c":"\u00e9\n"}`,
		"\xef\xbb\xbf{\"bom\":1}",
		`{"a":1,}`, `[1,2,]`,
		"{\n  // note\n  \"a\": 1 /* tail */\n}",
		`{"id": {{placeholder_id}}, "n": 2}`,
		"{\"a\":1}\n{\"a\":2}\n",
	}
	for _, s := range ok {
		if err := Validate([]byte(s)); err != nil {
			t.Errorf("Validate(%q) = %v", s, err)
		}
	}
	bad := []string{
		``, `   `, `{`, `[1,2`, `{"a"}`, `{"a":}`, `{a:1}`, `[1 2]`, `01x`, `-`, `1.`, `1e`,
		`tru`, `nul`, `"abc`, `"a\x"`, `"\u12"`, `"\u12zz"`, "\"a\x01\"", `{"a":1}}`, `[1],[2]`,
		`/* open`, `{{unterminated`, "{{a\n}}", `@`, `{"a":1 "b":2}`, `"\`,
		strings.Repeat("[", maxDepth+2) + strings.Repeat("]", maxDepth+2),
	}
	for _, s := range bad {
		err := Validate([]byte(s))
		var se *SyntaxError
		if err == nil || !errors.As(err, &se) {
			t.Errorf("Validate(%q) = %v, want a SyntaxError", s, err)
		} else if !strings.Contains(se.Error(), "invalid JSON") {
			t.Errorf("error text %q", se.Error())
		}
	}
}

func TestKindString(t *testing.T) {
	for k, want := range map[Kind]string{Missing: "missing", Null: "null", Bool: "bool", Number: "number", String: "string", Object: "object", Array: "array", Template: "template"} {
		if k.String() != want {
			t.Errorf("%d.String() = %q", k, k.String())
		}
	}
	if !(Cell{Kind: Object}).Nested() || (Cell{Kind: String}).Nested() {
		t.Error("Nested must report containers only")
	}
}

func TestUnquote(t *testing.T) {
	cases := map[string]string{
		`"plain"`:           "plain",
		`"a\nb\t\"c\"\\\/"`: "a\nb\t\"c\"\\/",
		`"\u00e9\u0041"`:    "éA",
		`"\ud83d\ude00"`:    "😀",
		`"\ud83d"`:          "\uFFFD",
		`"\b\f\r"`:          "\b\f\r",
		`"\u12"`:            `\u12`,
		`"\uzzzz"`:          "\uFFFD",
		`noquotes`:          "noquotes",
		`"`:                 `"`,
	}
	for in, want := range cases {
		if got := Unquote([]byte(in)); got != want {
			t.Errorf("Unquote(%s) = %q, want %q", in, got, want)
		}
	}
}
