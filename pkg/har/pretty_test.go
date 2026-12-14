package har

import (
	"strings"
	"testing"
)

func bracesOut(t *testing.T, src string, css bool) string {
	t.Helper()
	out, _ := beautifyBraces([]byte(src), css)
	return string(out)
}

func TestBeautifyBracesKeepsNewlineAfterLineComment(t *testing.T) {
	got := bracesOut(t, "// c\nfoo();\nvar a = 1\nvar b = 2", false)
	if got != "// c\nfoo();\nvar a = 1\nvar b = 2" {
		t.Errorf("got %q", got)
	}
	got = bracesOut(t, "function f(){// note\r\nreturn 1;}", false)
	if got != "function f(){\n  // note\n  return 1;\n}" {
		t.Errorf("comment inside a block: got %q", got)
	}
	got = bracesOut(t, "call(a, // first\nb);", false)
	if !strings.Contains(got, "// first\n") || strings.Contains(got, "// firstb") {
		t.Errorf("comment inside parentheses swallowed the next line: %q", got)
	}
	got = bracesOut(t, "a();// last", false)
	if got != "a();\n// last" {
		t.Errorf("comment at the end of input: got %q", got)
	}
}

func TestBeautifyBracesNoTokenGlueWithoutSemicolons(t *testing.T) {
	got := bracesOut(t, "var a = 1\nvar b = 2\nreturn\nx", false)
	if got != "var a = 1\nvar b = 2\nreturn\nx" {
		t.Errorf("got %q", got)
	}
	got = bracesOut(t, "let a = 1\r\nlet b = 2\r\n", false)
	if got != "let a = 1\nlet b = 2" {
		t.Errorf("CRLF source: got %q", got)
	}
	got = bracesOut(t, "for (var k\nin obj) {x()}", false)
	if strings.Contains(got, "kin") {
		t.Errorf("words glued inside parentheses: %q", got)
	}
	got = bracesOut(t, "function f(){\n  var a = 1\n\n\n  var b = 2\n}", false)
	if got != "function f(){\n  var a = 1\n  var b = 2\n}" {
		t.Errorf("indented source without semicolons: got %q", got)
	}
}

func TestBeautifyBracesCSSDescendantSelector(t *testing.T) {
	got := bracesOut(t, "div\np{color:red}", true)
	if strings.Contains(got, "divp") {
		t.Errorf("selectors glued: %q", got)
	}
	if got != "div\np{\n  color:red\n}" {
		t.Errorf("got %q", got)
	}
	got = bracesOut(t, "h1,\nh2{margin:0}", true)
	if got != "h1,\nh2{\n  margin:0\n}" {
		t.Errorf("selector list: got %q", got)
	}
}

func TestBeautifyBracesSourceNewlinesDoNotBreakJoinedClosers(t *testing.T) {
	cases := map[string]string{
		"if(a){b;}\nelse{c;}":        "if(a){\n  b;\n} else{\n  c;\n}",
		"try{a;}\n  catch(e){b;}":    "try{\n  a;\n} catch(e){\n  b;\n}",
		"p.then(function(){a;}\n);":  "p.then(function(){\n  a;\n});",
		"f(function(){a;}\n).g();":   "f(function(){\n  a;\n}).g();",
		"var o={a:1}\n,p=2;":         "var o={\n  a:1\n},p=2;",
		"for(var i=0;\ni<3;\ni++){}": "for(var i=0; i<3; i++){\n}",
	}
	for src, want := range cases {
		if got := bracesOut(t, src, false); got != want {
			t.Errorf("beautifyBraces(%q)\n got %q\nwant %q", src, got, want)
		}
	}
}

func TestBeautifyBracesAlreadyFormattedIsStable(t *testing.T) {
	src := "function f(){\n  // note\n  var a = 1\n  if(a){\n    g();\n  } else {\n    h();\n  }\n}"
	out, changed := beautifyBraces([]byte(src), false)
	if changed || string(out) != src {
		t.Errorf("formatted source changed (%v):\n%s", changed, out)
	}
}
