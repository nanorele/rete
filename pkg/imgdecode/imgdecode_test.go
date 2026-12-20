package imgdecode

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/bmp"
)

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 255 / max(w, 1)), G: uint8(y * 255 / max(h, 1)), B: 90, A: 255})
		}
	}
	return img
}

func encodeJPEG(t *testing.T, w, h, q int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradient(w, h), &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradient(w, h)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStrippedHeaderLayout(t *testing.T) {
	h := strippedHeader()
	if len(h) != 623 {
		t.Fatalf("header length = %d, want 623", len(h))
	}
	if h[strippedHeightAt-6] != 0xff || h[strippedHeightAt-5] != 0xc0 {
		t.Fatalf("SOF0 marker not where the dimension offsets expect it")
	}
	if !bytes.HasSuffix(h, []byte{0x3f, 0x00}) {
		t.Fatalf("header must end with the SOS spectral selection")
	}
	lum := scaleQuant(lumQuant)
	if lum[0] != 40 || lum[1] != 28 || lum[8] != 33 {
		t.Fatalf("luminance table not scaled to quality 20: %v", lum[:9])
	}
	chrom := scaleQuant(chromQuant)
	if chrom[0] != 43 || chrom[63] != 248 {
		t.Fatalf("chrominance table not scaled to quality 20: %d %d", chrom[0], chrom[63])
	}
}

func TestStripInflateRoundTrip(t *testing.T) {
	for _, sz := range []image.Point{{40, 26}, {18, 40}, {1, 1}, {255, 7}} {
		src := encodeJPEG(t, sz.X, sz.Y, strippedQuality)
		stripped, ok := Strip(src)
		if !ok {
			t.Fatalf("%v: Strip failed", sz)
		}
		if stripped[0] != 1 || int(stripped[1]) != sz.Y || int(stripped[2]) != sz.X {
			t.Fatalf("%v: stripped prefix = %v", sz, stripped[:3])
		}
		if !IsStripped(stripped) || Sniff(stripped) != "JPEG" {
			t.Fatalf("%v: stripped payload not recognised", sz)
		}
		full, ok := InflateStripped(stripped)
		if !ok {
			t.Fatalf("%v: inflate failed", sz)
		}
		img, format, err := image.Decode(bytes.NewReader(full))
		if err != nil || format != "jpeg" {
			t.Fatalf("%v: decode inflated: %v %q", sz, err, format)
		}
		if img.Bounds().Size() != sz {
			t.Fatalf("inflated size = %v, want %v", img.Bounds().Size(), sz)
		}
		if got := Normalize(stripped); !bytes.Equal(got, full) {
			t.Fatalf("%v: Normalize must inflate stripped payloads", sz)
		}
	}
}

func TestStripRejects(t *testing.T) {
	cases := map[string][]byte{
		"empty":    nil,
		"not jpeg": []byte("plain text payload"),
		"png":      encodePNG(t, 4, 4),
		"big":      encodeJPEG(t, 300, 10, 20),
		"trunc":    encodeJPEG(t, 8, 8, 20)[:30],
	}
	for name, in := range cases {
		if _, ok := Strip(in); ok {
			t.Errorf("%s: Strip accepted invalid input", name)
		}
	}
}

func TestIsStrippedBounds(t *testing.T) {
	cases := []struct {
		in   []byte
		want bool
	}{
		{[]byte{1, 10, 10, 0}, true},
		{[]byte{1, 0, 10, 0}, false},
		{[]byte{1, 10, 0, 0}, false},
		{[]byte{2, 10, 10, 0}, false},
		{[]byte{1, 10, 10}, false},
		{append([]byte{1, 2, 2}, make([]byte, strippedMaxBytes)...), false},
	}
	for i, c := range cases {
		if got := IsStripped(c.in); got != c.want {
			t.Errorf("case %d: IsStripped = %v, want %v", i, got, c.want)
		}
	}
	if _, ok := InflateStripped([]byte{0, 1, 2, 3}); ok {
		t.Error("InflateStripped accepted a non-stripped payload")
	}
	plain := []byte("not an image")
	if got := Normalize(plain); !bytes.Equal(got, plain) {
		t.Error("Normalize must pass non-stripped data through")
	}
}

func icoWith(entries ...[]byte) []byte {
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, [3]uint16{0, 1, uint16(len(entries))})
	off := 6 + 16*len(entries)
	for i, e := range entries {
		dir := make([]byte, 16)
		dir[0], dir[1] = byte(8*(i+1)), byte(8*(i+1))
		binary.LittleEndian.PutUint32(dir[8:12], uint32(len(e)))
		binary.LittleEndian.PutUint32(dir[12:16], uint32(off))
		out.Write(dir)
		off += len(e)
	}
	for _, e := range entries {
		out.Write(e)
	}
	return out.Bytes()
}

func bmpDIB(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, gradient(w, h)); err != nil {
		t.Fatal(err)
	}
	dib := bytes.Clone(buf.Bytes()[14:])
	binary.LittleEndian.PutUint32(dib[8:12], uint32(2*h))
	return dib
}

func TestICOFormats(t *testing.T) {
	pngICO := icoWith(encodePNG(t, 8, 8), encodePNG(t, 16, 16))
	if Sniff(pngICO) != "ICO" {
		t.Fatalf("Sniff(png ico) = %q", Sniff(pngICO))
	}
	img, format, err := image.Decode(bytes.NewReader(pngICO))
	if err != nil || format != "ico" {
		t.Fatalf("decode png ico: %v %q", err, format)
	}
	if img.Bounds().Dx() != 16 {
		t.Fatalf("ico must pick the largest entry, got %v", img.Bounds())
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(pngICO))
	if err != nil || cfg.Width != 16 {
		t.Fatalf("ico config: %v %+v", err, cfg)
	}

	bmpICO := icoWith(bmpDIB(t, 6, 5))
	img, _, err = image.Decode(bytes.NewReader(bmpICO))
	if err != nil {
		t.Fatalf("decode bmp ico: %v", err)
	}
	if img.Bounds().Size() != image.Pt(6, 5) {
		t.Fatalf("bmp ico size = %v", img.Bounds().Size())
	}
	cfg, _, err = image.DecodeConfig(bytes.NewReader(bmpICO))
	if err != nil || cfg.Height != 5 {
		t.Fatalf("bmp ico config: %v %+v", err, cfg)
	}
}

func TestICOBroken(t *testing.T) {
	cases := map[string][]byte{
		"no entries":  {0, 0, 1, 0, 0, 0},
		"short dir":   {0, 0, 1, 0, 2, 0, 1},
		"bad offset":  icoWith([]byte{1, 2, 3})[:22],
		"short dib":   icoWith(make([]byte, 12)),
		"bad dib hdr": icoWith(append([]byte{200, 0, 0, 0}, make([]byte, 40)...)),
	}
	for name, in := range cases {
		if _, _, err := image.Decode(bytes.NewReader(in)); err == nil {
			t.Errorf("%s: expected decode error", name)
		}
	}
}

func TestSniff(t *testing.T) {
	cases := map[string]struct {
		in   []byte
		want string
	}{
		"png":   {encodePNG(t, 2, 2), "PNG"},
		"jpeg":  {encodeJPEG(t, 2, 2, 80), "JPEG"},
		"gif":   {[]byte("GIF89a......"), "GIF"},
		"webp":  {[]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "WEBP"},
		"bmp":   {[]byte("BM\x00\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00"), "BMP"},
		"tiffl": {[]byte("II*\x00\x08\x00\x00\x00"), "TIFF"},
		"tiffb": {[]byte("MM\x00*\x00\x00\x00\x08"), "TIFF"},
		"text":  {[]byte("{\"k\":1}"), ""},
		"ico0":  {[]byte{0, 0, 1, 0, 0, 0}, ""},
	}
	for name, c := range cases {
		if got := Sniff(c.in); got != c.want {
			t.Errorf("%s: Sniff = %q, want %q", name, got, c.want)
		}
	}
}
