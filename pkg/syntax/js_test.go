package syntax

import "testing"

func TestTokenizeJSCommentTerminatorKeepsTrailingByte(t *testing.T) {
	src := []byte(`a/* c */b`)
	toks := TokenizeJS(src)
	validateTokens(t, src, toks)
	if len(toks) != 3 {
		t.Fatalf("tokens = %+v, want ident, comment, ident", toks)
	}
	if toks[1].Kind != TokComment || toks[1].Start != 1 || toks[1].End() != 8 {
		t.Errorf("comment token = %+v, want [1,8)", toks[1])
	}
	if toks[2].Kind != TokPlain || toks[2].Start != 8 {
		t.Errorf("trailing token = %+v, want plain ident at 8", toks[2])
	}
	for _, in := range []string{`/*`, `/**`, `/*/`, `x /* c *`} {
		u := []byte(in)
		ut := TokenizeJS(u)
		last := ut[len(ut)-1]
		if last.Kind != TokComment || int(last.End()) != len(u) {
			t.Errorf("%q: last token = %+v, want comment ending at %d", in, last, len(u))
		}
	}
}

func TestTokenizeJSPendingNameDoesNotLeak(t *testing.T) {
	cases := []struct {
		src  string
		word string
		want TokenKind
	}{
		{`const v = map.get(key);`, "key", TokPlain},
		{`map.set(k, v)`, "k", TokPlain},
		{`arr.map(function (x) { return x })`, "x", TokPlain},
		{`var o = { get: 1, foo: 2 }`, "foo", TokPlain},
		{`var o = { set: 1, bar: 2 }`, "bar", TokPlain},
		{`var f = function () {}; total = 1`, "total", TokPlain},
		{`new (pick())(arg)`, "pick", TokFunction},
		{`new (pick())(arg)`, "arg", TokPlain},
		{`x = get + other`, "other", TokPlain},
	}
	for _, c := range cases {
		if k := kindOf(t, c.src, c.word); k != c.want {
			t.Errorf("%q: %q kind=%d, want %d", c.src, c.word, k, c.want)
		}
	}
}

func TestTokenizeJSDefinersStillNameTheNextIdentifier(t *testing.T) {
	cases := []struct {
		src  string
		word string
		want TokenKind
	}{
		{`function foo() {}`, "foo", TokFunction},
		{`function* gen() {}`, "gen", TokFunction},
		{`function * spaced() {}`, "spaced", TokFunction},
		{`class A extends B {}`, "A", TokType},
		{`var m = new Map()`, "Map", TokFunction},
		{`var w = new Widget`, "Widget", TokFunction},
		{`class C { get value() { return 1 } }`, "value", TokFunction},
		{`class C { set value(v) {} }`, "value", TokFunction},
		{`class C { get value() { return 1 } }`, "get", TokKeyword},
		{"function\n  named() {}", "named", TokFunction},
		{`function /* c */ commented() {}`, "commented", TokFunction},
	}
	for _, c := range cases {
		if k := kindOf(t, c.src, c.word); k != c.want {
			t.Errorf("%q: %q kind=%d, want %d", c.src, c.word, k, c.want)
		}
	}
}

func TestTokenizeJSMemberKeywordIsProperty(t *testing.T) {
	cases := []struct {
		src  string
		word string
		want TokenKind
	}{
		{`a.catch(b)`, "catch", TokFunction},
		{`a.delete(b)`, "delete", TokFunction},
		{`m.get(k)`, "get", TokFunction},
		{`a?.type`, "type", TokProperty},
		{`o.default`, "default", TokProperty},
		{`window.location`, "location", TokProperty},
		{`window.location`, "window", TokType},
		{`globalThis.fetch(u)`, "fetch", TokFunction},
		{`o.true`, "true", TokProperty},
		{`o.null`, "null", TokProperty},
		{`f(...rest)`, "rest", TokPlain},
		{`f(...typeof x)`, "typeof", TokKeyword},
		{`[...Array(3)]`, "Array", TokType},
		{`try {} catch (e) {}`, "catch", TokKeyword},
		{`typeof x`, "typeof", TokKeyword},
		{`a.b.class`, "class", TokProperty},
	}
	for _, c := range cases {
		if k := kindOf(t, c.src, c.word); k != c.want {
			t.Errorf("%q: %q kind=%d, want %d", c.src, c.word, k, c.want)
		}
	}
}

func TestTokenizeJSMemberNamedLikeADefinerDoesNotNameTheNextIdentifier(t *testing.T) {
	if k := kindOf(t, `a.new(b)`, "b"); k != TokPlain {
		t.Errorf("argument after .new kind=%d, want plain", k)
	}
	if k := kindOf(t, `o.class.name`, "name"); k != TokProperty {
		t.Errorf("property after .class kind=%d, want property", k)
	}
}
