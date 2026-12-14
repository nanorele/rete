package theme

import (
	"image/color"
	"testing"

	"rete/pkg/syntax"
)

func TestColorForToken(t *testing.T) {
	sp := SyntaxPalette{
		Plain:       color.NRGBA{R: 1},
		String:      color.NRGBA{R: 2},
		Number:      color.NRGBA{R: 3},
		Bool:        color.NRGBA{R: 4},
		Null:        color.NRGBA{R: 5},
		Key:         color.NRGBA{R: 6},
		Punctuation: color.NRGBA{R: 7},
		Operator:    color.NRGBA{R: 8},
		Keyword:     color.NRGBA{R: 9},
		Type:        color.NRGBA{R: 10},
		Comment:     color.NRGBA{R: 11},
		Brackets: [3]color.NRGBA{
			{R: 20}, {R: 21}, {R: 22},
		},
	}
	cases := []struct {
		kind syntax.TokenKind
		want color.NRGBA
	}{
		{syntax.TokString, sp.String},
		{syntax.TokNumber, sp.Number},
		{syntax.TokBool, sp.Bool},
		{syntax.TokNull, sp.Null},
		{syntax.TokKey, sp.Key},
		{syntax.TokPunctuation, sp.Punctuation},
		{syntax.TokOperator, sp.Operator},
		{syntax.TokKeyword, sp.Keyword},
		{syntax.TokType, sp.Type},
		{syntax.TokComment, sp.Comment},
	}
	for _, tc := range cases {
		if got := sp.ColorForToken(tc.kind, 0, false); got != tc.want {
			t.Errorf("kind=%v got=%v want=%v", tc.kind, got, tc.want)
		}
	}

	if got := sp.ColorForToken(syntax.TokenKind(255), 0, false); got != sp.Plain {
		t.Errorf("unknown kind should return Plain, got %v", got)
	}

	if got := sp.ColorForToken(syntax.TokBracket, 0, true); got != sp.Brackets[0] {
		t.Errorf("bracket depth 0 cycle: %v", got)
	}
	if got := sp.ColorForToken(syntax.TokBracket, 1, true); got != sp.Brackets[1] {
		t.Errorf("bracket depth 1 cycle: %v", got)
	}
	if got := sp.ColorForToken(syntax.TokBracket, 4, true); got != sp.Brackets[1] {
		t.Errorf("bracket depth 4 should wrap to index 1: %v", got)
	}

	if got := sp.ColorForToken(syntax.TokBracket, 0, false); got != sp.Punctuation {
		t.Errorf("bracket no-cycle should be Punctuation, got %v", got)
	}
}
