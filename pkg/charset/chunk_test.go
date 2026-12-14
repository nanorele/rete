package charset

import (
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

func chunkDecodeAll(t *testing.T, data []byte, contentType string, size int) string {
	t.Helper()
	var out strings.Builder
	off := 0
	for rounds := 0; off < len(data); rounds++ {
		if rounds > len(data)+8 {
			t.Fatalf("no progress at offset %d of %d", off, len(data))
		}
		end := min(off+size, len(data))
		head := data[:min(len(data), 4096)]
		dec := NewChunkDecoder(head, contentType)
		chunk, consumed := dec.Decode(data[off:end], off == 0, end == len(data))
		if consumed == 0 && end < len(data) {
			t.Fatalf("a %d byte chunk at offset %d consumed nothing", end-off, off)
		}
		out.Write(chunk)
		off += consumed
	}
	return out.String()
}

func TestChunkDecoderUTF8KeepsSplitRunesWhole(t *testing.T) {
	want := "aя€𝄞" + strings.Repeat("жё€𝄞", 50)
	for size := 4; size <= 11; size++ {
		got := chunkDecodeAll(t, []byte(want), "text/plain", size)
		if got != want {
			t.Fatalf("chunk size %d: got %q", size, got)
		}
	}
}

func TestChunkDecoderUTF8StripsBOMOnlyFromFirstChunk(t *testing.T) {
	data := []byte("\xEF\xBB\xBFabc\xEF\xBB\xBFdef")
	if got := chunkDecodeAll(t, data, "", 6); got != "abc\uFEFFdef" {
		t.Fatalf("got %q", got)
	}
}

func TestChunkDecoderUTF8AtEOFKeepsIncompleteTail(t *testing.T) {
	out, consumed := NewChunkDecoder(nil, "").Decode([]byte("ab\xD1"), false, true)
	if consumed != 3 || string(out) != "ab\xD1" {
		t.Fatalf("at EOF consumed=%d out=%q", consumed, out)
	}
	out, consumed = NewChunkDecoder(nil, "").Decode([]byte("ab\xD1"), false, false)
	if consumed != 2 || string(out) != "ab" {
		t.Fatalf("mid-stream consumed=%d out=%q", consumed, out)
	}
}

func TestChunkDecoderKeepsCharsetSniffedFromHead(t *testing.T) {
	want := `<meta charset="windows-1251">` + strings.Repeat("Привет, мир! ", 400)
	encoded, err := charmap.Windows1251.NewEncoder().String(want)
	if err != nil {
		t.Fatal(err)
	}
	got := chunkDecodeAll(t, []byte(encoded), "text/html", 1000)
	if got != want {
		t.Fatalf("later chunks lost the sniffed charset: %q", got[:min(len(got), 120)])
	}
}

func TestChunkDecoderMultiByteCharsetAcrossChunks(t *testing.T) {
	want := "a" + strings.Repeat("日本語テキスト", 300)
	encoded, err := japanese.ShiftJIS.NewEncoder().String(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{7, 64, 1001} {
		got := chunkDecodeAll(t, []byte(encoded), "text/plain; charset=shift_jis", size)
		if got != want {
			t.Fatalf("chunk size %d: decoded text differs (replacement chars: %d)", size, strings.Count(got, string(utf8.RuneError)))
		}
	}
}

func TestChunkDecoderUTF16WithBOMAcrossChunks(t *testing.T) {
	want := strings.Repeat("ключ: значение 𝄞\n", 200)
	for _, endian := range []unicode.Endianness{unicode.LittleEndian, unicode.BigEndian} {
		encoded, err := unicode.UTF16(endian, unicode.UseBOM).NewEncoder().String(want)
		if err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{9, 501} {
			got := chunkDecodeAll(t, []byte(encoded), "application/json", size)
			if got != want {
				t.Fatalf("endian %v chunk size %d: decoded text differs (replacement chars: %d)", endian, size, strings.Count(got, string(utf8.RuneError)))
			}
		}
	}
}

func TestChunkDecoderNilReceiverDecodesUTF8(t *testing.T) {
	var d *ChunkDecoder
	out, consumed := d.Decode([]byte("plain"), true, true)
	if string(out) != "plain" || consumed != 5 {
		t.Fatalf("out=%q consumed=%d", out, consumed)
	}
}
