package fontsubset

import (
	"testing"
)

func TestEmojiRangesInvariants(t *testing.T) {
	for i, r := range emojiRanges {
		if r[0] > r[1] {
			t.Errorf("emojiRanges[%d] = %#x..%#x is inverted", i, r[0], r[1])
		}
		if r[1] > 0x10FFFF {
			t.Errorf("emojiRanges[%d] end %#x is not a valid rune", i, r[1])
		}
		if i > 0 && r[0] <= emojiRanges[i-1][1] {
			t.Errorf("emojiRanges[%d] start %#x overlaps or is unsorted vs previous end %#x",
				i, r[0], emojiRanges[i-1][1])
		}
	}
}

func TestIsEmojiCodepointMatchesLinearScan(t *testing.T) {
	inRange := func(r rune) bool {
		for _, rg := range emojiRanges {
			if r >= rg[0] && r <= rg[1] {
				return true
			}
		}
		return false
	}
	for r := rune(0); r <= 0x1FBFF; r++ {
		want := inRange(r)
		if r == '#' || r == '*' || (r >= '0' && r <= '9') {
			want = false
		}
		if got := IsEmojiCodepoint(r); got != want {
			t.Fatalf("IsEmojiCodepoint(U+%04X) = %v, want %v", r, got, want)
		}
	}
}

func TestIsEmojiCodepointBoundaries(t *testing.T) {
	cases := []struct {
		name string
		r    rune
		want bool
	}{
		{"below first range", 0x00A8, false},
		{"first range start", 0x00A9, true},
		{"gap after first range", 0x00AA, false},
		{"last range end", 0x1FAF8, true},
		{"above last range", 0x1FAF9, false},
		{"far above", 0x10FFFF, false},
		{"negative", -1, false},
		{"zero", 0, false},
		{"range start", 0x2194, true},
		{"range end", 0x2199, true},
		{"inside range", 0x2196, true},
		{"just before range", 0x2193, false},
		{"just after range", 0x219A, false},
		{"keycap hash excluded", '#', false},
		{"keycap star excluded", '*', false},
		{"keycap zero excluded", '0', false},
		{"keycap nine excluded", '9', false},
		{"cjk not emoji", 0x4E2D, false},
		{"cyrillic not emoji", 0x0416, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsEmojiCodepoint(c.r); got != c.want {
				t.Errorf("IsEmojiCodepoint(U+%04X) = %v, want %v", c.r, got, c.want)
			}
		})
	}
}
