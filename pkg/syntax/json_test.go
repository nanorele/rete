package syntax

import "testing"

func TestTokenizeJSONCommentTerminatorKeepsTrailingByte(t *testing.T) {
	src := []byte(`{/* c */}`)
	toks := TokenizeJSON(src)
	validateTokens(t, src, toks)
	if len(toks) != 3 {
		t.Fatalf("tokens = %+v, want bracket, comment, bracket", toks)
	}
	if toks[1].Kind != TokComment || toks[1].Start != 1 || toks[1].End() != 8 {
		t.Errorf("comment token = %+v, want [1,8)", toks[1])
	}
	if toks[2].Kind != TokBracket || toks[2].Start != 8 || toks[2].Depth != 0 {
		t.Errorf("last token = %+v, want depth-0 bracket at 8", toks[2])
	}
}

func TestTokenizeJSONUnterminatedBlockCommentRunsToEnd(t *testing.T) {
	for _, in := range []string{`/*`, `/**`, `/*/`, `/* c *`, `[/* c`} {
		src := []byte(in)
		toks := TokenizeJSON(src)
		validateTokens(t, src, toks)
		last := toks[len(toks)-1]
		if last.Kind != TokComment || int(last.End()) != len(src) {
			t.Errorf("%q: last token = %+v, want comment ending at %d", in, last, len(src))
		}
	}
	src := []byte(`/* c */`)
	toks := TokenizeJSON(src)
	if len(toks) != 1 || toks[0].Kind != TokComment || int(toks[0].End()) != len(src) {
		t.Errorf("terminated comment at end = %+v", toks)
	}
}
