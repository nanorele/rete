package charset

import (
	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

type ChunkDecoder struct {
	enc encoding.Encoding
}

func NewChunkDecoder(head []byte, contentType string) *ChunkDecoder {
	return &ChunkDecoder{enc: bodyEncoding(head, contentType)}
}

func (d *ChunkDecoder) Decode(src []byte, first, atEOF bool) ([]byte, int) {
	if d == nil || d.enc == nil {
		end := len(src)
		if !atEOF {
			end = completeUTF8Prefix(src)
		}
		out := src[:end]
		if first {
			out = stripUTF8BOM(out)
		}
		return out, end
	}
	dec := d.enc.NewDecoder()
	dst := make([]byte, 0, len(src)+len(src)/2+64)
	consumed := 0
	for {
		nDst, nSrc, err := dec.Transform(dst[len(dst):cap(dst)], src[consumed:], atEOF)
		dst = dst[:len(dst)+nDst]
		consumed += nSrc
		if err == transform.ErrShortDst {
			grown := make([]byte, len(dst), 2*cap(dst)+4096)
			copy(grown, dst)
			dst = grown
			continue
		}
		if err != nil && err != transform.ErrShortSrc {
			dst = append(dst, src[consumed:]...)
			consumed = len(src)
		}
		break
	}
	if first {
		dst = stripUTF8BOM(dst)
	}
	return dst, consumed
}

func completeUTF8Prefix(b []byte) int {
	for i := 1; i <= 3 && i <= len(b); i++ {
		c := b[len(b)-i]
		if c&0xC0 == 0x80 {
			continue
		}
		need := 1
		switch {
		case c >= 0xF0:
			need = 4
		case c >= 0xE0:
			need = 3
		case c >= 0xC0:
			need = 2
		}
		if i < need {
			return len(b) - i
		}
		break
	}
	return len(b)
}
