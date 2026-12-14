package workspace

import (
	"io"
	"os"
	"sync"

	"rete/internal/ui/binview"
	"rete/internal/ui/settings"
	"rete/pkg/charset"
	"rete/pkg/osopen"
	"rete/pkg/syntax"
	"rete/pkg/textutil"
)

const previewBatchSize = 8 * 1024 * 1024

func previewBatchLimit() int64 {
	mb := settings.PreviewMaxMB
	if mb < 1 {
		mb = 100
	}
	return int64(mb) << 20
}

var previewBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, previewBatchSize)
		return &b
	},
}

func getPreviewBuf(size int64) ([]byte, func()) {
	if size <= previewBatchSize {
		bp := previewBufPool.Get().(*[]byte)
		buf := (*bp)[:size]
		return buf, func() { previewBufPool.Put(bp) }
	}
	buf := make([]byte, size)
	return buf, func() {}
}

func looksLikeJSON(data []byte) bool {
	for _, b := range data {
		switch b {
		case ' ', '\t', '\n', '\r':
			continue
		case '{', '[':
			return true
		default:
			return false
		}
	}
	return false
}

func loadPreviewFromFile(path string, totalSize int64, state *JSONFormatterState, contentType string, binMode binview.Mode) (string, int64, bool, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, false, false
	}
	defer func() { _ = f.Close() }()

	var probe [64]byte
	pn, _ := f.Read(probe[:])
	isJSON := settings.AutoFormatJSON &&
		(looksLikeJSON(probe[:pn]) || syntax.Detect(contentType, nil) == syntax.LangJSON)

	batchSize := previewBatchLimit()
	readSize := totalSize
	if readSize > batchSize {
		readSize = batchSize
	}

	_, _ = f.Seek(0, io.SeekStart)
	data, release := getPreviewBuf(readSize)
	n, _ := io.ReadFull(f, data)
	data = data[:n]

	if binview.IsBinary(data, contentType) {
		result := binview.FormatTotal(data, binMode, int(totalSize))
		release()
		return result, totalSize, false, true
	}

	decoded, consumed := decodePreviewChunk(charset.NewChunkDecoder(data, contentType), data, true, int64(n) >= totalSize)

	var result string
	if isJSON {
		result = formatJSON(decoded, state)
	} else {
		result = textutil.SanitizeBytes(decoded)
	}
	release()
	return result, int64(consumed), isJSON, false
}

func decodePreviewChunk(dec *charset.ChunkDecoder, data []byte, first, atEOF bool) ([]byte, int) {
	decoded, consumed := dec.Decode(data, first, atEOF)
	if consumed == 0 && len(data) > 0 {
		return dec.Decode(data, first, true)
	}
	return decoded, consumed
}

func (t *RequestTab) reformatBinaryResponse() {
	if t.respFile == "" {
		return
	}
	f, err := os.Open(t.respFile)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, binview.MaxRender)
	n, _ := io.ReadFull(f, buf)
	t.RespEditor.SetText(binview.FormatTotal(buf[:n], t.RespBin.Mode, int(t.respSize)))
	t.invalidateSearchCache()
}

func (t *RequestTab) loadMorePreview() {
	loaded := t.previewLoaded.Load()
	if t.respFile == "" || loaded >= t.respSize || t.respBinary {
		return
	}
	if !t.previewLoading.CompareAndSwap(false, true) {
		return
	}

	filePath := t.respFile
	offset := loaded
	batchLimit := previewBatchLimit()
	readSize := t.respSize - loaded
	if readSize > batchLimit {
		readSize = batchLimit
	}
	win := t.window
	isJSON := t.respIsJSON
	contentType := t.respContentType
	totalSize := t.respSize
	reqID := t.requestID.Load()
	state := t.jsonFmtState

	go func() {
		chunk := appendChunk{requestID: reqID, loadMore: true}
		defer func() {
			t.appendChan <- chunk
			if win != nil {
				win.Invalidate()
			}
		}()
		f, err := os.Open(filePath)
		if err != nil {
			return
		}
		defer func() { _ = f.Close() }()
		head := make([]byte, charsetSniffWindow)
		hn, _ := f.ReadAt(head, 0)
		_, _ = f.Seek(offset, io.SeekStart)

		data, release := getPreviewBuf(readSize)
		n, _ := io.ReadFull(f, data)
		data = data[:n]

		dec := charset.NewChunkDecoder(head[:hn], contentType)
		decoded, consumed := decodePreviewChunk(dec, data, false, offset+int64(n) >= totalSize)

		if isJSON {
			t.jsonStateMu.Lock()
			chunk.text = formatJSON(decoded, state)
			t.jsonStateMu.Unlock()
		} else {
			chunk.text = textutil.SanitizeBytes(decoded)
		}
		release()
		chunk.consumed = int64(consumed)
	}()
}

func OpenFile(path string) { _ = osopen.Open(path) }

func openFileInExplorer(path string) { _ = osopen.Reveal(path) }
