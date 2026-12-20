package imgdecode

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"sync"

	"golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const strippedQuality = 20

var lumQuant = [64]byte{
	16, 11, 12, 14, 12, 10, 16, 14,
	13, 14, 18, 17, 16, 19, 24, 40,
	26, 24, 22, 22, 24, 49, 35, 37,
	29, 40, 58, 51, 61, 60, 57, 51,
	56, 55, 64, 72, 92, 78, 64, 68,
	87, 69, 55, 56, 80, 109, 81, 87,
	95, 98, 103, 104, 103, 62, 77, 113,
	121, 112, 100, 120, 92, 101, 103, 99,
}

var chromQuant = func() [64]byte {
	var q [64]byte
	head := []byte{17, 18, 18, 24, 21, 24, 47, 26, 26, 47}
	for i := range q {
		q[i] = 99
	}
	copy(q[:], head)
	return q
}()

var dcBits = [2][16]byte{
	{0, 1, 5, 1, 1, 1, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0},
	{0, 3, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0, 0, 0, 0, 0},
}

var dcVals = []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}

var acBits = [2][16]byte{
	{0, 2, 1, 3, 3, 2, 4, 3, 5, 5, 4, 4, 0, 0, 1, 125},
	{0, 2, 1, 2, 4, 4, 3, 4, 7, 5, 4, 4, 0, 1, 2, 119},
}

var acVals = [2][]byte{
	{
		0x01, 0x02, 0x03, 0x00, 0x04, 0x11, 0x05, 0x12,
		0x21, 0x31, 0x41, 0x06, 0x13, 0x51, 0x61, 0x07,
		0x22, 0x71, 0x14, 0x32, 0x81, 0x91, 0xa1, 0x08,
		0x23, 0x42, 0xb1, 0xc1, 0x15, 0x52, 0xd1, 0xf0,
		0x24, 0x33, 0x62, 0x72, 0x82, 0x09, 0x0a, 0x16,
		0x17, 0x18, 0x19, 0x1a, 0x25, 0x26, 0x27, 0x28,
		0x29, 0x2a, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39,
		0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49,
		0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59,
		0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69,
		0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79,
		0x7a, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89,
		0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98,
		0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7,
		0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6,
		0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3, 0xc4, 0xc5,
		0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4,
		0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xe1, 0xe2,
		0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea,
		0xf1, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8,
		0xf9, 0xfa,
	},
	{
		0x00, 0x01, 0x02, 0x03, 0x11, 0x04, 0x05, 0x21,
		0x31, 0x06, 0x12, 0x41, 0x51, 0x07, 0x61, 0x71,
		0x13, 0x22, 0x32, 0x81, 0x08, 0x14, 0x42, 0x91,
		0xa1, 0xb1, 0xc1, 0x09, 0x23, 0x33, 0x52, 0xf0,
		0x15, 0x62, 0x72, 0xd1, 0x0a, 0x16, 0x24, 0x34,
		0xe1, 0x25, 0xf1, 0x17, 0x18, 0x19, 0x1a, 0x26,
		0x27, 0x28, 0x29, 0x2a, 0x35, 0x36, 0x37, 0x38,
		0x39, 0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48,
		0x49, 0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58,
		0x59, 0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68,
		0x69, 0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78,
		0x79, 0x7a, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87,
		0x88, 0x89, 0x8a, 0x92, 0x93, 0x94, 0x95, 0x96,
		0x97, 0x98, 0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5,
		0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4,
		0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3,
		0xc4, 0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2,
		0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda,
		0xe2, 0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9,
		0xea, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8,
		0xf9, 0xfa,
	},
}

const (
	strippedHeightAt = 164
	strippedWidthAt  = 166
	strippedMaxBytes = 64 << 10
)

func scaleQuant(q [64]byte) []byte {
	scale := 5000 / strippedQuality
	out := make([]byte, 64)
	for i, v := range q {
		x := (int(v)*scale + 50) / 100
		out[i] = byte(min(max(x, 1), 255))
	}
	return out
}

func segment(marker byte, body ...[]byte) []byte {
	n := 2
	for _, b := range body {
		n += len(b)
	}
	out := []byte{0xff, marker, byte(n >> 8), byte(n)}
	for _, b := range body {
		out = append(out, b...)
	}
	return out
}

var strippedHeader = sync.OnceValue(func() []byte {
	var h []byte
	h = append(h, 0xff, 0xd8)
	h = append(h, segment(0xe0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"))...)
	h = append(h, segment(0xdb, []byte{0}, scaleQuant(lumQuant))...)
	h = append(h, segment(0xdb, []byte{1}, scaleQuant(chromQuant))...)
	h = append(h, segment(0xc0, []byte{8, 0, 0, 0, 0, 3, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1})...)
	h = append(h, segment(0xc4, []byte{0x00}, dcBits[0][:], dcVals)...)
	h = append(h, segment(0xc4, []byte{0x10}, acBits[0][:], acVals[0])...)
	h = append(h, segment(0xc4, []byte{0x01}, dcBits[1][:], dcVals)...)
	h = append(h, segment(0xc4, []byte{0x11}, acBits[1][:], acVals[1])...)
	h = append(h, segment(0xda, []byte{3, 1, 0, 2, 0x11, 3, 0x11, 0, 0x3f, 0})...)
	return h
})

func IsStripped(b []byte) bool {
	return len(b) > 3 && len(b) <= strippedMaxBytes && b[0] == 1 && b[1] > 0 && b[2] > 0
}

func InflateStripped(b []byte) ([]byte, bool) {
	if !IsStripped(b) {
		return nil, false
	}
	head := strippedHeader()
	out := make([]byte, 0, len(head)+len(b)-3+2)
	out = append(out, head...)
	out[strippedHeightAt] = b[1]
	out[strippedWidthAt] = b[2]
	out = append(out, b[3:]...)
	out = append(out, 0xff, 0xd9)
	return out, true
}

func Strip(jpegData []byte) ([]byte, bool) {
	if len(jpegData) < 4 || jpegData[0] != 0xff || jpegData[1] != 0xd8 {
		return nil, false
	}
	h, w := 0, 0
	i := 2
	for i+4 <= len(jpegData) {
		if jpegData[i] != 0xff {
			return nil, false
		}
		marker := jpegData[i+1]
		n := int(jpegData[i+2])<<8 | int(jpegData[i+3])
		if n < 2 || i+2+n > len(jpegData) {
			return nil, false
		}
		switch marker {
		case 0xc0:
			if n < 7 {
				return nil, false
			}
			h = int(jpegData[i+5])<<8 | int(jpegData[i+6])
			w = int(jpegData[i+7])<<8 | int(jpegData[i+8])
		case 0xda:
			if h <= 0 || w <= 0 || h > 255 || w > 255 {
				return nil, false
			}
			end := len(jpegData)
			if jpegData[end-2] == 0xff && jpegData[end-1] == 0xd9 {
				end -= 2
			}
			start := i + 2 + n
			if start > end {
				return nil, false
			}
			return append([]byte{1, byte(h), byte(w)}, jpegData[start:end]...), true
		}
		i += 2 + n
	}
	return nil, false
}

func Sniff(b []byte) string {
	if f := SniffContainer(b); f != "" {
		return f
	}
	if IsStripped(b) {
		return "JPEG"
	}
	return ""
}

func SniffContainer(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "JPEG"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "GIF"
	case len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "WEBP"
	case len(b) >= 16 && b[0] == 'B' && b[1] == 'M' && bytes.Equal(b[6:10], []byte{0, 0, 0, 0}) && b[15] == 0:
		return "BMP"
	case bytes.HasPrefix(b, []byte("II*\x00")), bytes.HasPrefix(b, []byte("MM\x00*")):
		return "TIFF"
	case isICO(b):
		return "ICO"
	}
	return ""
}

func isICO(b []byte) bool {
	if len(b) < 6 || !bytes.HasPrefix(b, []byte{0, 0, 1, 0}) {
		return false
	}
	n := binary.LittleEndian.Uint16(b[4:6])
	return n > 0 && n <= 256
}

type icoEntry struct {
	w, h   int
	size   int
	offset int
}

func icoEntries(data []byte) ([]icoEntry, error) {
	if !isICO(data) {
		return nil, errors.New("ico: bad header")
	}
	n := int(binary.LittleEndian.Uint16(data[4:6]))
	if len(data) < 6+16*n {
		return nil, errors.New("ico: truncated directory")
	}
	out := make([]icoEntry, 0, n)
	for i := range n {
		e := data[6+16*i:]
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		size := int(binary.LittleEndian.Uint32(e[8:12]))
		off := int(binary.LittleEndian.Uint32(e[12:16]))
		if size <= 0 || off < 0 || off+size > len(data) || off+size < off {
			continue
		}
		out = append(out, icoEntry{w: w, h: h, size: size, offset: off})
	}
	if len(out) == 0 {
		return nil, errors.New("ico: no images")
	}
	return out, nil
}

func largestICO(data []byte) ([]byte, error) {
	entries, err := icoEntries(data)
	if err != nil {
		return nil, err
	}
	best := entries[0]
	for _, e := range entries[1:] {
		if e.w*e.h > best.w*best.h {
			best = e
		}
	}
	return data[best.offset : best.offset+best.size], nil
}

func dibToBMP(dib []byte) ([]byte, error) {
	if len(dib) < 40 {
		return nil, errors.New("ico: short bitmap")
	}
	hdrSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	if hdrSize < 40 || hdrSize > len(dib) {
		return nil, errors.New("ico: bad bitmap header")
	}
	fixed := bytes.Clone(dib)
	h := int32(binary.LittleEndian.Uint32(fixed[8:12]))
	binary.LittleEndian.PutUint32(fixed[8:12], uint32(h/2))
	bpp := int(binary.LittleEndian.Uint16(fixed[14:16]))
	colors := int(binary.LittleEndian.Uint32(fixed[32:36]))
	if colors == 0 && bpp <= 8 {
		colors = 1 << bpp
	}
	pixOff := 14 + hdrSize + colors*4
	out := make([]byte, 14, 14+len(fixed))
	out[0], out[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(out[2:6], uint32(14+len(fixed)))
	binary.LittleEndian.PutUint32(out[10:14], uint32(pixOff))
	return append(out, fixed...), nil
}

func icoImage(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	img, err := largestICO(data)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(img, []byte("\x89PNG")) {
		return img, nil
	}
	return dibToBMP(img)
}

func decodeICO(r io.Reader) (image.Image, error) {
	img, err := icoImage(r)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(img, []byte("\x89PNG")) {
		m, _, err := image.Decode(bytes.NewReader(img))
		return m, err
	}
	return bmp.Decode(bytes.NewReader(img))
}

func decodeICOConfig(r io.Reader) (image.Config, error) {
	img, err := icoImage(r)
	if err != nil {
		return image.Config{}, err
	}
	if bytes.HasPrefix(img, []byte("\x89PNG")) {
		c, _, err := image.DecodeConfig(bytes.NewReader(img))
		return c, err
	}
	return bmp.DecodeConfig(bytes.NewReader(img))
}

func init() {
	image.RegisterFormat("ico", "\x00\x00\x01\x00", decodeICO, decodeICOConfig)
}

func Normalize(data []byte) []byte {
	if Sniff(data) == "JPEG" && data[0] == 1 {
		if out, ok := InflateStripped(data); ok {
			return out
		}
	}
	return data
}
