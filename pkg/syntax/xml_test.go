package syntax

import "testing"

func TestTokenizeHTMLUnterminatedTypeAttrDoesNotPanic(t *testing.T) {
	inputs := []string{
		`<input type="`,
		`<input type='`,
		`<script type="x`,
		`<p type="a><b>text</b>`,
		"<script type=\"\n</script>",
		`<html><body><input type="`,
	}
	for _, in := range inputs {
		src := []byte(in)
		for _, toks := range [][]Token{TokenizeHTML(src), Tokenize(LangHTML, src)} {
			validateTokens(t, src, toks)
			if len(toks) == 0 {
				t.Fatalf("%q: no tokens", in)
			}
			last := toks[len(toks)-1]
			if last.Kind != TokString || int(last.End()) != len(src) {
				t.Errorf("%q: last token = %+v, want TokString ending at %d", in, last, len(src))
			}
		}
	}
}

func TestTokenizeHTMLUnterminatedTypeAttrKeepsWholeValue(t *testing.T) {
	src := []byte(`<script type="application/json`)
	toks := TokenizeHTML(src)
	last := toks[len(toks)-1]
	if got := string(src[last.Start:last.End()]); got != `"application/json` {
		t.Fatalf("value token = %q", got)
	}
	closed := []byte(`<script type="application/json">{"a":1}</script>`)
	found := false
	for _, tk := range TokenizeHTML(closed) {
		if tk.Kind == TokKey && string(closed[tk.Start:tk.End()]) == `"a"` {
			found = true
		}
	}
	if !found {
		t.Fatalf("closed type attribute no longer selects the JSON tokenizer")
	}
}

func TestTokenizeAnyPrefixDoesNotPanic(t *testing.T) {
	samples := map[Lang]string{
		LangHTML: `<!doctype html><html><head><script type="application/json">{"a":[1,2]}</script><style>a{}</style></head><body class='x' id=y><!-- c --><input type="text"/><![CDATA[z]]></body></html>`,
		LangXML:  `<?xml version="1.0"?><a b="c" d='e'><!-- c --><![CDATA[x]]><f/></a>`,
		LangJSON: `{"a":[1,2.5e3,true,null,"s\"t"],/* c */"b":{}}// d`,
		LangJS:   "function* g(a){/* c */return `t${a}`+/re[/]x/g.test('s')?.b;}// d\nclass A extends B{get v(){return new Map()}}",
		LangYAML: "a: &x 1\nb: [1, {c: d}]\ne: |\n  text\nf: \"q\" # c\n",
		LangForm: "a=1&b=%20c;d=e",
	}
	for lang, doc := range samples {
		for n := 0; n <= len(doc); n++ {
			src := []byte(doc[:n])
			validateTokens(t, src, Tokenize(lang, src))
		}
	}
}

func TestTokenizeMarkupCommentTerminatorKeepsTrailingBytes(t *testing.T) {
	cases := []struct {
		src      string
		html     bool
		kind     TokenKind
		tokenEnd int
	}{
		{`<!--c-->ok`, false, TokComment, 8},
		{`<!--c-->o`, false, TokComment, 8},
		{`<p></p><!-- c -->ok`, true, TokComment, 17},
		{`<![CDATA[x]]>ok`, false, TokString, 13},
		{`<![CDATA[x]]>o`, false, TokString, 13},
		{`<!--c-->`, false, TokComment, 8},
		{`<!---->`, false, TokComment, 7},
		{`<!--`, false, TokComment, 4},
		{`<!---`, false, TokComment, 5},
		{`<!--c--`, false, TokComment, 7},
		{`<![CDATA[x]]`, false, TokString, 12},
	}
	for _, c := range cases {
		src := []byte(c.src)
		toks := tokenizeMarkup(src, c.html)
		validateTokens(t, src, toks)
		var got *Token
		for i := range toks {
			if toks[i].Kind == c.kind {
				got = &toks[i]
			}
		}
		if got == nil {
			t.Errorf("%q: no token of kind %d in %+v", c.src, c.kind, toks)
			continue
		}
		if int(got.End()) != c.tokenEnd {
			t.Errorf("%q: token ends at %d, want %d", c.src, got.End(), c.tokenEnd)
		}
	}
}
