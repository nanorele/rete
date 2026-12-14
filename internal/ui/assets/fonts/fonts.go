package fonts

import (
	"bytes"
	_ "embed"
	"io"
	"os"
	"sync"

	"rete/internal/ui/widgets"
	"rete/pkg/fontsubset"

	"github.com/andybalholm/brotli"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/font/opentype"
)

//go:embed ttf/Inter-Regular.ttf.br
var fontInterRegular []byte

//go:embed ttf/Inter-Bold.ttf.br
var fontInterBold []byte

//go:embed ttf/JetBrainsMono-Regular.ttf.br
var fontJBMRegular []byte

//go:embed ttf/JetBrainsMono-Bold.ttf.br
var fontJBMBold []byte

//go:embed ttf/JetBrainsMono-Italic.ttf.br
var fontJBMItalic []byte

//go:embed ttf/JetBrainsMono-BoldItalic.ttf.br
var fontJBMBoldItalic []byte

//go:embed ttf/NotoColorEmoji.ttf.br
var fontNotoColorEmoji []byte

//go:embed ttf/NotoSansHebrew-Regular.ttf.br
var fontNotoHebrew []byte

//go:embed ttf/NotoSansArabic-Regular.ttf.br
var fontNotoArabic []byte

//go:embed ttf/NotoSansThai-Regular.ttf.br
var fontNotoThai []byte

//go:embed ttf/NotoSansDevanagari-Regular.ttf.br
var fontNotoDevanagari []byte

//go:embed ttf/NotoSansBengali-Regular.ttf.br
var fontNotoBengali []byte

//go:embed ttf/NotoSansTamil-Regular.ttf.br
var fontNotoTamil []byte

//go:embed ttf/NotoSansTelugu-Regular.ttf.br
var fontNotoTelugu []byte

//go:embed ttf/NotoSansKannada-Regular.ttf.br
var fontNotoKannada []byte

//go:embed ttf/NotoSansMalayalam-Regular.ttf.br
var fontNotoMalayalam []byte

//go:embed ttf/NotoSansGujarati-Regular.ttf.br
var fontNotoGujarati []byte

//go:embed ttf/NotoSansGurmukhi-Regular.ttf.br
var fontNotoGurmukhi []byte

//go:embed ttf/NotoSansSinhala-Regular.ttf.br
var fontNotoSinhala []byte

//go:embed ttf/NotoSansGeorgian-Regular.ttf.br
var fontNotoGeorgian []byte

//go:embed ttf/NotoSansArmenian-Regular.ttf.br
var fontNotoArmenian []byte

//go:embed ttf/NotoSansKhmer-Regular.ttf.br
var fontNotoKhmer []byte

//go:embed ttf/NotoSansLao-Regular.ttf.br
var fontNotoLao []byte

//go:embed ttf/NotoSansMyanmar-Regular.ttf.br
var fontNotoMyanmar []byte

//go:embed ttf/NotoSansEthiopic-Regular.ttf.br
var fontNotoEthiopic []byte

//go:embed ttf/NotoSansCJK-Regular.otf.br
var fontNotoCJK []byte

var embeddedFonts = map[string][]byte{
	"Inter-Regular.ttf":              fontInterRegular,
	"Inter-Bold.ttf":                 fontInterBold,
	"JetBrainsMono-Regular.ttf":      fontJBMRegular,
	"JetBrainsMono-Bold.ttf":         fontJBMBold,
	"JetBrainsMono-Italic.ttf":       fontJBMItalic,
	"JetBrainsMono-BoldItalic.ttf":   fontJBMBoldItalic,
	"NotoColorEmoji.ttf":             fontNotoColorEmoji,
	"NotoSansHebrew-Regular.ttf":     fontNotoHebrew,
	"NotoSansArabic-Regular.ttf":     fontNotoArabic,
	"NotoSansThai-Regular.ttf":       fontNotoThai,
	"NotoSansDevanagari-Regular.ttf": fontNotoDevanagari,
	"NotoSansBengali-Regular.ttf":    fontNotoBengali,
	"NotoSansTamil-Regular.ttf":      fontNotoTamil,
	"NotoSansTelugu-Regular.ttf":     fontNotoTelugu,
	"NotoSansKannada-Regular.ttf":    fontNotoKannada,
	"NotoSansMalayalam-Regular.ttf":  fontNotoMalayalam,
	"NotoSansGujarati-Regular.ttf":   fontNotoGujarati,
	"NotoSansGurmukhi-Regular.ttf":   fontNotoGurmukhi,
	"NotoSansSinhala-Regular.ttf":    fontNotoSinhala,
	"NotoSansGeorgian-Regular.ttf":   fontNotoGeorgian,
	"NotoSansArmenian-Regular.ttf":   fontNotoArmenian,
	"NotoSansKhmer-Regular.ttf":      fontNotoKhmer,
	"NotoSansLao-Regular.ttf":        fontNotoLao,
	"NotoSansMyanmar-Regular.ttf":    fontNotoMyanmar,
	"NotoSansEthiopic-Regular.ttf":   fontNotoEthiopic,
	"NotoSansCJK-Regular.otf":        fontNotoCJK,
}

func Load(name string) ([]byte, error) {
	b, ok := embeddedFonts[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.ReadAll(brotli.NewReader(bytes.NewReader(b)))
}

var (
	appFontsOnce sync.Once
	appFonts     []font.FontFace
)

func Collection() []font.FontFace {
	appFontsOnce.Do(func() { appFonts = buildFontCollection() })
	return appFonts
}

func buildFontCollection() []font.FontFace {
	var fonts []font.FontFace

	loadTextFont := func(name string) (opentype.Face, bool) {
		b, err := Load(name)
		if err != nil {
			return opentype.Face{}, false
		}
		stripped, err := fontsubset.SubsetEmoji(b)
		if err != nil {
			stripped = b
		}
		face, err := opentype.Parse(stripped)
		if err != nil {
			return opentype.Face{}, false
		}
		return face, true
	}

	addUIFace := func(name string) bool {
		face, ok := loadTextFont(name)
		if !ok {
			return false
		}
		fonts = append(fonts, font.FontFace{Font: face.Font(), Face: face})
		return true
	}
	interLoaded := addUIFace("Inter-Regular.ttf")
	addUIFace("Inter-Bold.ttf")
	if !interLoaded {
		fonts = gofont.Collection()
	}

	addJBM := func(name string, style font.Style, weight font.Weight) {
		face, ok := loadTextFont(name)
		if !ok {
			return
		}
		fonts = append(fonts, font.FontFace{
			Font: font.Font{
				Typeface: widgets.MonoFamilyName,
				Style:    style,
				Weight:   weight,
			},
			Face: face,
		})
	}

	addJBM("JetBrainsMono-Regular.ttf", font.Regular, font.Normal)
	addJBM("JetBrainsMono-Bold.ttf", font.Regular, font.Bold)
	addJBM("JetBrainsMono-Italic.ttf", font.Italic, font.Normal)
	addJBM("JetBrainsMono-BoldItalic.ttf", font.Italic, font.Bold)

	return fonts
}
