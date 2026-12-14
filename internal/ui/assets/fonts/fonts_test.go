package fonts

import (
	"io"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"rete/internal/ui/widgets"
	"rete/pkg/fontsubset"

	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/opentype"
	"github.com/nanorele/gio/io/system"
	"github.com/nanorele/gio/text"
	"golang.org/x/image/math/fixed"
)

func TestLoadEmbeddedTTF(t *testing.T) {
	b, err := Load("Inter-Regular.ttf")
	if err != nil {
		t.Fatalf("loadEmbeddedTTF(Inter-Regular.ttf) error: %v", err)
	}
	if len(b) == 0 {
		t.Fatal("loadEmbeddedTTF returned empty font")
	}
	if _, err := Load("DoesNotExist.ttf"); err == nil {
		t.Error("loadEmbeddedTTF(DoesNotExist.ttf) = nil error, want error")
	}
}

func TestEmbeddedFontsDecompress(t *testing.T) {
	for name := range embeddedFonts {
		b, err := Load(name)
		if err != nil {
			t.Errorf("loadEmbeddedTTF(%q) error: %v", name, err)
			continue
		}
		if len(b) == 0 {
			t.Errorf("loadEmbeddedTTF(%q) decompressed to 0 bytes", name)
		}
	}
}

func TestEmojiFontMetadata(t *testing.T) {
	b, err := Load("NotoColorEmoji.ttf")
	if err != nil {
		t.Fatalf("load NotoColorEmoji: %v", err)
	}
	face, err := opentype.Parse(b)
	if err != nil {
		t.Fatalf("parse NotoColorEmoji: %v", err)
	}
	fnt := face.Font()
	t.Logf("Family: %q  Style: %v  Weight: %v", fnt.Typeface, fnt.Style, fnt.Weight)
	if fnt.Typeface != widgets.EmojiTypeface {
		t.Errorf("emoji font typeface = %q, want %q", fnt.Typeface, widgets.EmojiTypeface)
	}
}

func buildShaper(t *testing.T) (*text.Shaper, []string) {
	var fonts []font.FontFace
	var faceNames []string

	addTextFont := func(name string) {
		b, err := Load(name)
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		stripped, err := fontsubset.SubsetEmoji(b)
		if err != nil {
			t.Fatalf("subset %s: %v", name, err)
		}
		face, err := opentype.Parse(stripped)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		fn := face.Font()
		fonts = append(fonts, font.FontFace{Font: fn, Face: face})
		faceNames = append(faceNames, name+"("+string(fn.Typeface)+")")
	}
	addJBM := func(name string, style font.Style, weight font.Weight) {
		b, err := Load(name)
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		stripped, err := fontsubset.SubsetEmoji(b)
		if err != nil {
			t.Fatalf("subset %s: %v", name, err)
		}
		face, err := opentype.Parse(stripped)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		fn := font.Font{Typeface: widgets.MonoFamilyName, Style: style, Weight: weight}
		fonts = append(fonts, font.FontFace{Font: fn, Face: face})
		faceNames = append(faceNames, name+"("+string(fn.Typeface)+")")
	}
	addEmojiFont := func(name string) {
		b, err := Load(name)
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		face, err := opentype.Parse(b)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		fn := face.Font()
		fonts = append(fonts, font.FontFace{Font: fn, Face: face})
		faceNames = append(faceNames, name+"("+string(fn.Typeface)+")")
	}

	addTextFont("Inter-Regular.ttf")
	addTextFont("Inter-Bold.ttf")
	addJBM("JetBrainsMono-Regular.ttf", font.Regular, font.Normal)
	addJBM("JetBrainsMono-Bold.ttf", font.Regular, font.Bold)
	addJBM("JetBrainsMono-Italic.ttf", font.Italic, font.Normal)
	addJBM("JetBrainsMono-BoldItalic.ttf", font.Italic, font.Bold)
	addEmojiFont("NotoColorEmoji.ttf")

	return text.NewShaper(text.NoSystemFonts(), text.WithCollection(fonts)), faceNames
}

func textFontPayloads(t *testing.T) []embeddedFont {
	files := []struct{ label, file string }{
		{"Inter-Regular", "Inter-Regular.ttf"},
		{"Inter-Bold", "Inter-Bold.ttf"},
		{"JetBrainsMono-Regular", "JetBrainsMono-Regular.ttf"},
		{"JetBrainsMono-Bold", "JetBrainsMono-Bold.ttf"},
		{"JetBrainsMono-Italic", "JetBrainsMono-Italic.ttf"},
		{"JetBrainsMono-BoldItalic", "JetBrainsMono-BoldItalic.ttf"},
	}
	out := make([]embeddedFont, 0, len(files))
	for _, f := range files {
		b, err := Load(f.file)
		if err != nil {
			t.Fatalf("load %s: %v", f.file, err)
		}
		out = append(out, embeddedFont{f.label, b})
	}
	return out
}

func buildFullShaper(t *testing.T) (*text.Shaper, int) {
	var fonts []font.FontFace

	parse := func(b []byte) opentype.Face {
		face, err := opentype.Parse(b)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return face
	}
	subset := func(name string) []byte {
		b, err := Load(name)
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		s, err := fontsubset.SubsetEmoji(b)
		if err != nil {
			t.Fatalf("subset %s: %v", name, err)
		}
		return s
	}
	addUI := func(name string) {
		face := parse(subset(name))
		fonts = append(fonts, font.FontFace{Font: face.Font(), Face: face})
	}
	addJBM := func(name string, style font.Style, weight font.Weight) {
		face := parse(subset(name))
		fn := font.Font{Typeface: widgets.MonoFamilyName, Style: style, Weight: weight}
		fonts = append(fonts, font.FontFace{Font: fn, Face: face})
	}

	addUI("Inter-Regular.ttf")
	addUI("Inter-Bold.ttf")
	addJBM("JetBrainsMono-Regular.ttf", font.Regular, font.Normal)
	addJBM("JetBrainsMono-Bold.ttf", font.Regular, font.Bold)
	addJBM("JetBrainsMono-Italic.ttf", font.Italic, font.Normal)
	addJBM("JetBrainsMono-BoldItalic.ttf", font.Italic, font.Bold)

	emoji := parse(mustEmbed(t, "NotoColorEmoji.ttf"))
	fonts = append(fonts, font.FontFace{Font: emoji.Font(), Face: emoji})

	firstFallback := len(fonts)
	for _, name := range fallbackFontFiles() {
		face := parse(mustEmbed(t, name))
		fonts = append(fonts, font.FontFace{Font: face.Font(), Face: face})
	}

	return text.NewShaper(text.NoSystemFonts(), text.WithCollection(fonts)), firstFallback
}

func mustEmbed(t *testing.T, name string) []byte {
	b, err := Load(name)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return b
}

func TestFontParseCost(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	names := append([]string{
		"Inter-Regular.ttf",
		"Inter-Bold.ttf",
		"JetBrainsMono-Regular.ttf",
		"JetBrainsMono-Bold.ttf",
		"JetBrainsMono-Italic.ttf",
		"JetBrainsMono-BoldItalic.ttf",
		"NotoColorEmoji.ttf",
	}, fallbackFontFiles()...)

	type row struct {
		name    string
		raw     int
		parsed  float64
		faceMem float64
	}
	var rows []row
	var totalRaw int
	var totalParsed, totalFace float64

	for _, n := range names {
		b, err := Load(n)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		before := snap()
		face, err := opentype.Parse(b)
		if err != nil {
			t.Fatalf("%s: parse: %v", n, err)
		}
		after := snap()
		f := face.Face()
		afterFace := snap()

		rows = append(rows, row{
			name:    n,
			raw:     len(b),
			parsed:  mb(after.HeapAlloc - before.HeapAlloc),
			faceMem: mb(afterFace.HeapAlloc - after.HeapAlloc),
		})
		totalRaw += len(b)
		totalParsed += mb(after.HeapAlloc - before.HeapAlloc)
		totalFace += mb(afterFace.HeapAlloc - after.HeapAlloc)
		runtime.KeepAlive(f)
		runtime.KeepAlive(face)
	}

	sort.Slice(rows, func(i, j int) bool { return rows[i].parsed > rows[j].parsed })
	os.Stdout.WriteString("\n=== per-font retained cost ===\n")
	t.Logf("%-34s %9s %9s %9s", "font", "raw MB", "parsed MB", "face MB")
	for _, r := range rows {
		t.Logf("%-34s %9.2f %9.2f %9.2f", r.name, float64(r.raw)/(1<<20), r.parsed, r.faceMem)
	}
	t.Logf("%-34s %9.2f %9.2f %9.2f", "TOTAL", float64(totalRaw)/(1<<20), totalParsed, totalFace)
}

func TestFontRawRetention(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	names := []string{
		"Inter-Regular.ttf",
		"JetBrainsMono-Regular.ttf",
		"NotoColorEmoji.ttf",
		"NotoSansCJK-Regular.otf",
	}

	os.Stdout.WriteString("\n=== raw byte retention after Parse ===\n")
	t.Logf("%-30s %8s %10s %10s", "font", "raw MB", "total MB", "leaked raw")
	for _, n := range names {
		before := snap()
		b, err := Load(n)
		if err != nil {
			t.Fatal(err)
		}
		raw := float64(len(b)) / (1 << 20)
		face, err := opentype.Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		f := face.Face()
		b = nil
		after := snap()
		total := mb(after.HeapAlloc - before.HeapAlloc)
		t.Logf("%-30s %8.2f %10.2f %10s", n, raw, total, map[bool]string{true: "YES", false: "no"}[total > raw*0.8])
		runtime.KeepAlive(f)
		runtime.KeepAlive(face)
	}
}

func TestLazyResolveCost(t *testing.T) {
	if os.Getenv("RETE_MEMBENCH") == "" {
		t.Skip("set RETE_MEMBENCH=1 to run")
	}
	bodies := make([]string, 20)
	for j := range bodies {
		var b strings.Builder
		for i := 0; i < 400; i++ {
			io.WriteString(&b, "{\"id\":"+strconv.Itoa(i)+",\"name\":\"item-"+strconv.Itoa(i)+"-"+strconv.Itoa(j)+"\",\"email\":\"user"+strconv.Itoa(i)+"@example.com\"},")
		}
		bodies[j] = b.String()
	}
	body := bodies[0]

	run := func(sh *text.Shaper) time.Duration {
		best := time.Hour
		for i := 0; i < 20; i++ {
			start := time.Now()
			sh.LayoutString(text.Parameters{
				PxPerEm:  fixed.I(20),
				MaxWidth: 1 << 20,
				Locale:   system.Locale{Language: "en", Direction: system.LTR},
				Font:     font.Font{Typeface: "Inter," + widgets.EmojiTypeface},
			}, bodies[i])
			for {
				if _, ok := sh.NextGlyph(); !ok {
					break
				}
			}
			if d := time.Since(start); d < best {
				best = d
			}
		}
		return best
	}

	eager := Collection()
	full := append([]font.FontFace{}, eager...)
	for _, lf := range buildLazyFontFaces() {
		ff, err := lf.Load()
		if err != nil {
			t.Fatal(err)
		}
		full = append(full, ff)
	}

	withLazy := run(text.NewShaper(text.NoSystemFonts(),
		text.WithCollection(eager), text.WithLazyCollection(buildLazyFontFaces())))
	withEager := run(text.NewShaper(text.NoSystemFonts(), text.WithCollection(full)))

	os.Stdout.WriteString("\n=== per-rune resolve cost (" + strconv.Itoa(len(body)) + " runes) ===\n")
	t.Logf("eager collection : %8.3fms", float64(withEager.Microseconds())/1000)
	t.Logf("lazy  collection : %8.3fms  (%+.1f%%)", float64(withLazy.Microseconds())/1000, 100*(float64(withLazy)/float64(withEager)-1))
}

func TestDigitsAndTextStayInTextFont(t *testing.T) {
	shaper, faceNames := buildShaper(t)
	cases := []struct {
		name        string
		s           string
		query       font.Font
		wantTextIdx int
	}{
		{"digits/Inter", "1234567890", font.Font{Typeface: "Inter," + widgets.EmojiTypeface}, interRegularIdx},
		{"hash/Inter", "#", font.Font{Typeface: "Inter," + widgets.EmojiTypeface}, interRegularIdx},
		{"asterisk/Inter", "*", font.Font{Typeface: "Inter," + widgets.EmojiTypeface}, interRegularIdx},
		{"latin/Inter", "Hello", font.Font{Typeface: "Inter," + widgets.EmojiTypeface}, interRegularIdx},
		{"cyrillic/Inter", "Привет", font.Font{Typeface: "Inter," + widgets.EmojiTypeface}, interRegularIdx},
		{"digits/Mono", "1234567890", font.Font{Typeface: widgets.MonoTypeface}, jbmRegularIdx},
		{"hash/Mono", "#", font.Font{Typeface: widgets.MonoTypeface}, jbmRegularIdx},
		{"asterisk/Mono", "*", font.Font{Typeface: widgets.MonoTypeface}, jbmRegularIdx},
		{"latin/Mono", "Hello", font.Font{Typeface: widgets.MonoTypeface}, jbmRegularIdx},
		{"digits/Empty", "1234567890", font.Font{}, interRegularIdx},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shaper.LayoutString(text.Parameters{
				PxPerEm:  fixed.I(20),
				MaxWidth: 1 << 20,
				Locale:   system.Locale{Language: "en", Direction: system.LTR},
				Font:     tc.query,
			}, tc.s)
			var adv fixed.Int26_6
			faces := map[int]int{}
			for {
				g, ok := shaper.NextGlyph()
				if !ok {
					break
				}
				if g.Advance == 0 && g.Runes == 0 {
					continue
				}
				adv += g.Advance
				faces[faceIdxFromGlyph(uint64(g.ID))]++
			}
			t.Logf("%s faces=%v advance=%v", tc.name, faces, adv)
			if adv == 0 {
				t.Errorf("%q: zero advance", tc.s)
			}
			if n := faces[emojiFaceIdx]; n > 0 {
				t.Errorf("%q: %d glyphs went through NotoColorEmoji — should be %s",
					tc.s, n, faceNames[tc.wantTextIdx])
			}
		})
	}
}

func TestDualUseBMPEmojiNowGoToEmojiFont(t *testing.T) {
	shaper, faceNames := buildShaper(t)
	cases := []struct {
		name string
		s    string
	}{
		{"heart ❤", "❤"},
		{"warning ⚠", "⚠"},
		{"sun ☀", "☀"},
		{"snowman ☃", "☃"},
		{"snowflake ❄", "❄"},
		{"lightning ⚡", "⚡"},
		{"white square ⬜", "⬜"},
		{"black square ⬛", "⬛"},
		{"telephone ☎", "☎"},
		{"airplane ✈", "✈"},
		{"hot bev ☕", "☕"},
		{"copyright ©", "©"},
		{"registered ®", "®"},
		{"tm ™", "™"},
		{"star ⭐", "⭐"},
	}
	queries := []font.Font{
		{Typeface: "Inter," + widgets.EmojiTypeface},
		{Typeface: widgets.MonoTypeface},
		{Typeface: "Inter," + widgets.EmojiTypeface, Weight: font.Bold},
		{Typeface: widgets.MonoTypeface, Style: font.Italic},
		{Typeface: ""},
	}
	for _, q := range queries {
		t.Run(string(q.Typeface)+"/"+q.Weight.String()+"/"+q.Style.String(), func(t *testing.T) {
			for _, tc := range cases {
				shaper.LayoutString(text.Parameters{
					PxPerEm:  fixed.I(20),
					MaxWidth: 1 << 20,
					Locale:   system.Locale{Language: "en", Direction: system.LTR},
					Font:     q,
				}, tc.s)
				var adv fixed.Int26_6
				faces := map[int]int{}
				for {
					g, ok := shaper.NextGlyph()
					if !ok {
						break
					}
					if g.Advance == 0 && g.Runes == 0 {
						continue
					}
					adv += g.Advance
					faces[faceIdxFromGlyph(uint64(g.ID))]++
				}
				t.Logf("  %-20s faces=%v advance=%v", tc.name, faces, adv)
				if adv == 0 {
					t.Errorf("%s: zero advance", tc.name)
				}
				for idx, cnt := range faces {
					if idx != emojiFaceIdx && cnt > 0 {
						t.Errorf("%s: face[%d]=%s used (want NotoColorEmoji)",
							tc.name, idx, faceNames[idx])
					}
				}
			}
		})
	}
}

func TestEmojiShapingPureEmojisUseEmojiFont(t *testing.T) {
	shaper, faceNames := buildShaper(t)
	t.Logf("Font collection:")
	for i, n := range faceNames {
		t.Logf("  face[%d] = %s", i, n)
	}

	cases := []struct {
		name string
		s    string
	}{
		{"😀", "\U0001F600"},
		{"🚀", "\U0001F680"},
		{"🎉", "\U0001F389"},
		{"👍", "\U0001F44D"},
		{"🇺🇸 flag", "\U0001F1FA\U0001F1F8"},
		{"🇯🇵 flag", "\U0001F1EF\U0001F1F5"},
		{"👨‍💻 ZWJ", "\U0001F468‍\U0001F4BB"},
		{"👍🏻 skin", "\U0001F44D\U0001F3FB"},
		{"🏳️‍🌈 rainbow", "\U0001F3F3️‍\U0001F308"},
		{"🙂", "\U0001F642"},
		{"🤔", "\U0001F914"},
		{"🔥", "\U0001F525"},
		{"🌍", "\U0001F30D"},
		{"👩‍🔬", "\U0001F469‍\U0001F52C"},
		{"👨‍👩‍👧‍👦 family", "\U0001F468‍\U0001F469‍\U0001F467‍\U0001F466"},
		{"🤦", "\U0001F926"},
		{"🐱", "\U0001F431"},
		{"🍎", "\U0001F34E"},
	}
	pxPerEm := fixed.I(20)
	queries := []font.Font{
		{Typeface: "Inter," + widgets.EmojiTypeface},
		{Typeface: widgets.MonoTypeface},
		{Typeface: ""},
	}
	for _, q := range queries {
		t.Run(string(q.Typeface), func(t *testing.T) {
			for _, tc := range cases {
				shaper.LayoutString(text.Parameters{
					PxPerEm:  pxPerEm,
					MaxWidth: 1 << 20,
					Locale:   system.Locale{Language: "en", Direction: system.LTR},
					Font:     q,
				}, tc.s)
				var advance fixed.Int26_6
				faces := map[int]int{}
				for {
					g, ok := shaper.NextGlyph()
					if !ok {
						break
					}
					if g.Advance == 0 && g.Runes == 0 {
						continue
					}
					advance += g.Advance
					faces[faceIdxFromGlyph(uint64(g.ID))]++
				}
				t.Logf("  %-25s faces=%v advance=%v", tc.name, faces, advance)
				if advance == 0 {
					t.Errorf("    zero advance for %q", tc.s)
				}
				for idx, cnt := range faces {
					if idx != emojiFaceIdx && cnt > 0 {
						t.Errorf("    %s: face[%d]=%s used (want emoji face[%d])",
							tc.name, idx, faceNames[idx], emojiFaceIdx)
					}
				}
			}
		})
	}
}

func TestNonEmojiUnicodeStillWorks(t *testing.T) {
	shaper, _ := buildShaper(t)
	cases := []struct {
		name string
		s    string
	}{
		{"latin", "Hello world"},
		{"cyrillic", "Привет мир"},
		{"greek", "Γειά σου κόσμε"},
		{"punctuation", "[]{}—«»…"},
		{"numbers", "1234567890"},
		{"latin+emoji", "hi 🚀"},
	}
	for _, tc := range cases {
		shaper.LayoutString(text.Parameters{
			PxPerEm:  fixed.I(20),
			MaxWidth: 1 << 20,
			Locale:   system.Locale{Language: "en", Direction: system.LTR},
			Font:     font.Font{Typeface: "Inter," + widgets.EmojiTypeface},
		}, tc.s)
		var adv fixed.Int26_6
		var gc int
		for {
			g, ok := shaper.NextGlyph()
			if !ok {
				break
			}
			gc++
			adv += g.Advance
		}
		t.Logf("%-20s glyphs=%d advance=%v", tc.name, gc, adv)
		if adv == 0 {
			t.Errorf("%q produced zero advance", tc.s)
		}
	}
}

func TestScriptFallbackCoverage(t *testing.T) {
	shaper, firstFallback := buildFullShaper(t)

	cases := []struct {
		name string
		s    string
		dir  system.TextDirection
	}{
		{"Hebrew", "שלום", system.RTL},
		{"Arabic", "مرحبا", system.RTL},
		{"Thai", "สวัสดี", system.LTR},
		{"Devanagari", "नमस्ते", system.LTR},
		{"Bengali", "ওহে", system.LTR},
		{"Tamil", "வணக்கம்", system.LTR},
		{"Telugu", "హలో", system.LTR},
		{"Kannada", "ಹಲೋ", system.LTR},
		{"Malayalam", "ഹലോ", system.LTR},
		{"Gujarati", "નમસ્તે", system.LTR},
		{"Gurmukhi", "ਸਤਿਸ੍ਰੀ", system.LTR},
		{"Sinhala", "ආයුබෝවන්", system.LTR},
		{"Georgian", "გამარჯობა", system.LTR},
		{"Armenian", "Բարեւ", system.LTR},
		{"Khmer", "សួស្តី", system.LTR},
		{"Lao", "ສະບາຍດີ", system.LTR},
		{"Myanmar", "မင်္ဂလာပါ", system.LTR},
		{"Ethiopic", "ሰላም", system.LTR},
		{"Han", "你好世界", system.LTR},
		{"Japanese", "こんにちは", system.LTR},
		{"Korean", "안녕하세요", system.LTR},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shaper.LayoutString(text.Parameters{
				PxPerEm:  fixed.I(20),
				MaxWidth: 1 << 20,
				Locale:   system.Locale{Language: "en", Direction: tc.dir},
				Font:     font.Font{Typeface: "Inter," + widgets.EmojiTypeface},
			}, tc.s)

			var adv fixed.Int26_6
			seen := map[int]int{}
			primary := 0
			for {
				g, ok := shaper.NextGlyph()
				if !ok {
					break
				}
				if g.Advance == 0 && g.Runes == 0 {
					continue
				}
				adv += g.Advance
				idx := faceIdxFromGlyph(uint64(g.ID))
				seen[idx]++
				if idx < firstFallback {
					primary++
				}
			}
			t.Logf("%-12s faces=%v advance=%v", tc.name, seen, adv)
			if adv == 0 {
				t.Fatalf("%s: zero advance", tc.name)
			}
			if primary > 0 {
				t.Errorf("%s: %d glyph(s) resolved to primary faces (idx<%d) = tofu/.notdef; script not covered: %v",
					tc.name, primary, firstFallback, seen)
			}
		})
	}
}

func TestSubsetIdempotent(t *testing.T) {
	for _, fc := range textFontPayloads(t) {
		t.Run(fc.name, func(t *testing.T) {
			once, err := fontsubset.SubsetEmoji(fc.data)
			if err != nil {
				t.Fatalf("first subset: %v", err)
			}
			twice, err := fontsubset.SubsetEmoji(once)
			if err != nil {
				t.Fatalf("second subset: %v", err)
			}
			if len(twice) > len(once) {
				t.Errorf("size grew on re-subset: %d → %d", len(once), len(twice))
			}
			face, err := opentype.Parse(twice)
			if err != nil {
				t.Fatalf("parse twice: %v", err)
			}
			f := face.Face().Font
			if gid, ok := f.Cmap.Lookup(0x2764); ok && gid != 0 {
				t.Errorf("❤ reappeared after re-subset")
			}
			if gid, ok := f.Cmap.Lookup('0'); !ok || gid == 0 {
				t.Errorf("digit 0 lost on re-subset")
			}
		})
	}
}

func TestSubsetKeepsTextCoverage(t *testing.T) {
	mustCover := []rune{
		'0', '1', '5', '9',
		'#', '*',
		'A', 'M', 'z',
		'(', ')', ',', '.', ' ',
		'я', 'А', 'Ё',
		'α', 'Ω',
	}
	for _, fc := range textFontPayloads(t) {
		t.Run(fc.name, func(t *testing.T) {
			out, err := fontsubset.SubsetEmoji(fc.data)
			if err != nil {
				t.Fatalf("SubsetEmoji: %v", err)
			}
			face, err := opentype.Parse(out)
			if err != nil {
				t.Fatalf("Parse subsetted: %v", err)
			}
			fnt := face.Face().Font
			for _, r := range mustCover {
				gid, ok := fnt.Cmap.Lookup(r)
				if !ok || gid == 0 {
					t.Errorf("U+%04X (%q) lost coverage (gid=%d ok=%v)", r, string(r), gid, ok)
				}
			}
		})
	}
}

func TestSubsetRemovesEmojiCoverage(t *testing.T) {
	emojisToCheck := []rune{
		0x00A9,
		0x00AE,
		0x2122,
		0x2600,
		0x2603,
		0x2614,
		0x2615,
		0x2618,
		0x2620,
		0x26A0,
		0x26A1,
		0x26C4,
		0x26FD,
		0x2705,
		0x2708,
		0x2728,
		0x2744,
		0x274C,
		0x2753,
		0x2757,
		0x2764,
		0x2B1C,
		0x2B50,
		0x2B55,
	}
	for _, fc := range textFontPayloads(t) {
		t.Run(fc.name, func(t *testing.T) {
			out, err := fontsubset.SubsetEmoji(fc.data)
			if err != nil {
				t.Fatalf("SubsetEmoji: %v", err)
			}
			face, err := opentype.Parse(out)
			if err != nil {
				t.Fatalf("Parse subsetted: %v", err)
			}
			fnt := face.Face().Font
			for _, r := range emojisToCheck {
				if gid, ok := fnt.Cmap.Lookup(r); ok && gid != 0 {
					t.Errorf("U+%04X still mapped to glyph %d after subset", r, gid)
				}
			}
		})
	}
}

func TestSubsetRoundTripParses(t *testing.T) {
	for _, fc := range textFontPayloads(t) {
		t.Run(fc.name, func(t *testing.T) {
			out, err := fontsubset.SubsetEmoji(fc.data)
			if err != nil {
				t.Fatalf("subset: %v", err)
			}
			if _, err := opentype.Parse(out); err != nil {
				t.Fatalf("opentype.Parse: %v", err)
			}
		})
	}
}

type embeddedFont struct {
	name string
	data []byte
}

const (
	interRegularIdx = 0
	interBoldIdx    = 1
	jbmRegularIdx   = 2
	jbmBoldIdx      = 3
	jbmItalicIdx    = 4
	jbmBoldItIdx    = 5
	emojiFaceIdx    = 6
)

func mb(v uint64) float64 { return float64(v) / (1 << 20) }

func snap() runtime.MemStats {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms
}
