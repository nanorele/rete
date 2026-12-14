package fontsubset

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestIsEmojiCodepoint(t *testing.T) {
	cases := []struct {
		r    rune
		want bool
	}{
		{'0', false}, {'5', false}, {'9', false},
		{'#', false}, {'*', false},
		{'A', false}, {'я', false}, {'α', false}, {' ', false},
		{'.', false}, {',', false}, {';', false},
		{0x00A9, true},
		{0x2764, true},
		{0x26A0, true},
		{0x2600, true},
		{0x2603, true},
		{0x26C4, true},
		{0x26A1, true},
		{0x2B1C, true},
		{0x260E, true},
		{0x2708, true},
		{0x2615, true},
		{0x1F600, true},
		{0x1F680, true},
		{0x1F1FA, true},
	}
	for _, c := range cases {
		if got := IsEmojiCodepoint(c.r); got != c.want {
			t.Errorf("IsEmojiCodepoint(U+%04X) = %v, want %v", c.r, got, c.want)
		}
	}
}

type fmt12Group struct {
	start, end, startGlyph uint32
}

func buildFormat12(groups []fmt12Group) []byte {
	total := 16 + len(groups)*12
	b := make([]byte, total)
	binary.BigEndian.PutUint16(b[0:2], 12)
	binary.BigEndian.PutUint32(b[4:8], uint32(total))
	binary.BigEndian.PutUint32(b[12:16], uint32(len(groups)))
	for i, g := range groups {
		off := 16 + i*12
		binary.BigEndian.PutUint32(b[off:], g.start)
		binary.BigEndian.PutUint32(b[off+4:], g.end)
		binary.BigEndian.PutUint32(b[off+8:], g.startGlyph)
	}
	return b
}

type encRec struct {
	platformID, encodingID uint16
	sub                    []byte
	rawOffset              uint32
	useRawOffset           bool
}

func buildCmap(recs []encRec) []byte {
	head := 4 + len(recs)*8
	body := head
	offsets := make([]uint32, len(recs))
	for i, r := range recs {
		offsets[i] = uint32(body)
		body += len(r.sub)
	}
	b := make([]byte, body)
	binary.BigEndian.PutUint16(b[2:4], uint16(len(recs)))
	for i, r := range recs {
		off := 4 + i*8
		binary.BigEndian.PutUint16(b[off:], r.platformID)
		binary.BigEndian.PutUint16(b[off+2:], r.encodingID)
		o := offsets[i]
		if r.useRawOffset {
			o = r.rawOffset
		}
		binary.BigEndian.PutUint32(b[off+4:], o)
		copy(b[offsets[i]:], r.sub)
	}
	return b
}

func fontWithCmap(cmap []byte, extra ...rawTable) []byte {
	tables := append([]rawTable{{"cmap", cmap}, {"head", newHead()}}, extra...)
	return buildSFNT(0x00010000, tables)
}

func subsetPairs(t *testing.T, out []byte) map[rune]uint32 {
	t.Helper()
	f, err := parseSFNT(out)
	if err != nil {
		t.Fatalf("parseSFNT(Subset(...)) error = %v", err)
	}
	cm, ok := f.tables[tagCmap]
	if !ok {
		t.Fatal("Subset() output has no cmap table")
	}
	pairs, err := parseUnicodeCmap(cm.data)
	if err != nil {
		t.Fatalf("parseUnicodeCmap(Subset(...)) error = %v", err)
	}
	return pairsToMap(pairs)
}

func TestSubsetErrors(t *testing.T) {
	sub := buildFormat12([]fmt12Group{{start: 'A', end: 'A', startGlyph: 1}})
	badCmap := buildFormat12([]fmt12Group{{start: 'A', end: 'A', startGlyph: 1}})
	binary.BigEndian.PutUint32(badCmap[4:8], uint32(len(badCmap)+4))

	cases := []struct {
		name    string
		ttf     []byte
		fn      func(rune) bool
		wantSub string
	}{
		{
			name:    "nil predicate",
			ttf:     fontWithCmap(buildCmap([]encRec{{platformID: 3, encodingID: 10, sub: sub}})),
			fn:      nil,
			wantSub: "shouldRemove is nil",
		},
		{
			name:    "not a font",
			ttf:     []byte("not a font at all"),
			fn:      func(rune) bool { return false },
			wantSub: "unsupported version",
		},
		{
			name:    "truncated header",
			ttf:     []byte{0, 1},
			fn:      func(rune) bool { return false },
			wantSub: "header truncated",
		},
		{
			name:    "cmap missing",
			ttf:     buildSFNT(0x00010000, []rawTable{{"head", newHead()}}),
			fn:      func(rune) bool { return false },
			wantSub: "cmap table missing",
		},
		{
			name:    "cmap unparsable",
			ttf:     fontWithCmap(buildCmap([]encRec{{platformID: 3, encodingID: 10, sub: badCmap}})),
			fn:      func(rune) bool { return false },
			wantSub: "past EOF",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := Subset(c.ttf, c.fn)
			if err == nil {
				t.Fatalf("Subset() error = nil, want error containing %q", c.wantSub)
			}
			if out != nil {
				t.Errorf("Subset() = %v, want nil on error", out)
			}
			if !strings.Contains(err.Error(), c.wantSub) {
				t.Errorf("Subset() error = %q, want it to contain %q", err, c.wantSub)
			}
			if !strings.HasPrefix(err.Error(), "fontsubset: ") {
				t.Errorf("Subset() error = %q, want a %q prefix", err, "fontsubset: ")
			}
		})
	}
}

func TestSubsetFiltering(t *testing.T) {
	cmap := buildCmap([]encRec{
		{platformID: 3, encodingID: 1, sub: buildFormat4([]fmt4Seg{
			{start: 'A', end: 'C', delta: 0},
			{start: 0xFFFF, end: 0xFFFF},
		}, nil)},
		{platformID: 3, encodingID: 10, sub: buildFormat12([]fmt12Group{
			{start: 0x1F600, end: 0x1F601, startGlyph: 900},
			{start: 0x4E00, end: 0x4E00, startGlyph: 500},
		})},
	})

	cases := []struct {
		name string
		fn   func(rune) bool
		want map[rune]uint32
	}{
		{
			name: "keep everything",
			fn:   func(rune) bool { return false },
			want: map[rune]uint32{'A': 'A', 'B': 'B', 'C': 'C', 0x1F600: 900, 0x1F601: 901, 0x4E00: 500},
		},
		{
			name: "drop everything",
			fn:   func(rune) bool { return true },
			want: map[rune]uint32{},
		},
		{
			name: "drop emoji",
			fn:   IsEmojiCodepoint,
			want: map[rune]uint32{'A': 'A', 'B': 'B', 'C': 'C', 0x4E00: 500},
		},
		{
			name: "drop ascii",
			fn:   func(r rune) bool { return r < 0x80 },
			want: map[rune]uint32{0x1F600: 900, 0x1F601: 901, 0x4E00: 500},
		},
		{
			name: "drop a single codepoint",
			fn:   func(r rune) bool { return r == 'B' },
			want: map[rune]uint32{'A': 'A', 'C': 'C', 0x1F600: 900, 0x1F601: 901, 0x4E00: 500},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ttf := fontWithCmap(cmap, rawTable{"glyf", []byte{1, 2, 3, 4, 5}})
			out, err := Subset(ttf, c.fn)
			if err != nil {
				t.Fatalf("Subset() error = %v", err)
			}
			got := subsetPairs(t, out)
			if len(got) != len(c.want) {
				t.Fatalf("Subset() cmap = %v, want %v", got, c.want)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("glyph for U+%04X = %d, want %d", k, got[k], v)
				}
			}

			f, err := parseSFNT(out)
			if err != nil {
				t.Fatalf("parseSFNT() error = %v", err)
			}
			if g := f.tables[tag("glyf")]; g == nil || !bytes.Equal(g.data, []byte{1, 2, 3, 4, 5}) {
				t.Errorf("glyf table was not preserved: %v", g)
			}
			if _, ok := f.tables[tagHead]; !ok {
				t.Error("head table was not preserved")
			}
			if got := tableChecksum(out); got != 0xB1B0AFBA {
				t.Errorf("whole-font checksum = %#x, want 0xB1B0AFBA", got)
			}
		})
	}
}

func TestSubsetDoesNotMutateInput(t *testing.T) {
	ttf := fontWithCmap(buildCmap([]encRec{{platformID: 3, encodingID: 10, sub: buildFormat12([]fmt12Group{
		{start: 0x1F600, end: 0x1F605, startGlyph: 10},
	})}}))
	orig := append([]byte(nil), ttf...)
	if _, err := Subset(ttf, func(rune) bool { return true }); err != nil {
		t.Fatalf("Subset() error = %v", err)
	}
	if !bytes.Equal(ttf, orig) {
		t.Error("Subset() mutated its input buffer")
	}
}

func TestSubsetEmoji(t *testing.T) {
	cmap := buildCmap([]encRec{{platformID: 3, encodingID: 10, sub: buildFormat12([]fmt12Group{
		{start: 'A', end: 'A', startGlyph: 1},
		{start: 0x2764, end: 0x2764, startGlyph: 2},
		{start: 0x4E2D, end: 0x4E2D, startGlyph: 3},
		{start: 0x1F600, end: 0x1F600, startGlyph: 4},
	})}})
	out, err := SubsetEmoji(fontWithCmap(cmap))
	if err != nil {
		t.Fatalf("SubsetEmoji() error = %v", err)
	}
	got := subsetPairs(t, out)
	want := map[rune]uint32{'A': 1, 0x4E2D: 3}
	if len(got) != len(want) {
		t.Fatalf("SubsetEmoji() cmap = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("glyph for U+%04X = %d, want %d", k, got[k], v)
		}
	}
}

func TestSubsetEmojiPropagatesError(t *testing.T) {
	if _, err := SubsetEmoji(nil); err == nil {
		t.Fatal("SubsetEmoji(nil) error = nil, want error")
	}
}
