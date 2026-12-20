package workspace

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"rete/internal/ui/settings"
	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"
	"rete/pkg/faker"
	"rete/pkg/syntax"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/font"
	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/transfer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"golang.org/x/image/math/fixed"
)

type RequestEditor struct {
	textCore

	cachedTotalRunes int
	runesCacheDirty  bool
	asciiOnly        bool
	asciiKnown       bool

	imeStart        int
	imeEnd          int
	imeSentSnippet  key.Snippet
	imeSentSel      key.Range
	imeSentSelValid bool
	crlf            bool

	blinkStart time.Time

	undoStack       []editOp
	redoStack       []editOp
	imeEchoRune     int
	imeEchoPending  bool
	suppressHistory bool

	dirty bool

	oversizeMsg string
}

const requestEditorSyncTokenizeMaxBytes = 256 * 1024

type editOp struct {
	pos       int
	deleted   []byte
	inserted  []byte
	selBefore int
	endBefore int
	selAfter  int
}

const requestEditorUndoLimit = 1000

const RequestBodyMaxBytes = 100 * 1024 * 1024

const requestEditorVarScanCutoff = 10 * 1024 * 1024

const maxShiftedTokenLen = 1<<16 - 1

func NewRequestEditor() *RequestEditor {
	return &RequestEditor{
		textCore: textCore{lineStarts: []int{0}},
	}
}

func (v *RequestEditor) SetText(s string) bool {
	if len(s) > RequestBodyMaxBytes {
		v.oversizeMsg = "Body exceeds 100 MB. Load from file instead."
		return false
	}
	v.oversizeMsg = ""
	if cap(v.text) < len(s) {
		v.text = make([]byte, 0, len(s))
	}
	v.text = append(v.text[:0], s...)
	v.crlf = strings.Contains(s, "\r\n")
	v.imeSentSelValid = false
	v.invalidateRuneCaches()
	v.rebuildLineStartsFrom(0)
	v.invalidateChunkHeights()
	v.padChunkHeights()
	v.wrapPlans = v.wrapPlans[:0]
	v.padWrapPlans()
	v.lastTotalH = 0
	v.imeSentSnippet = key.Snippet{}
	v.scrollY = 0
	v.scrollX = 0
	v.maxLineWidth = 0
	v.lineWStale = false
	v.highlightStart = 0
	v.highlightEnd = 0
	v.searchSpans = nil
	v.selStart = 0
	v.selEnd = 0
	v.dragActive = false
	v.stickBottom = false
	v.anchorByte = 0
	v.anchorFrac = 0
	v.anchorValid = false
	v.cancelReveal()
	v.undoStack = v.undoStack[:0]
	v.redoStack = v.redoStack[:0]
	return true
}

func (v *RequestEditor) IsOverSoftLimit() bool {
	return len(v.text) >= RequestBodyMaxBytes
}

func (v *RequestEditor) OversizeMsg() string { return v.oversizeMsg }

func (v *RequestEditor) DismissOversize() { v.oversizeMsg = "" }

func (v *RequestEditor) SizeBytes() int { return len(v.text) }

func (v *RequestEditor) LoadFromReader(r io.Reader) error {
	limited := io.LimitReader(r, int64(RequestBodyMaxBytes)+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		v.oversizeMsg = "Load failed: " + err.Error()
		return err
	}
	if len(data) > RequestBodyMaxBytes {
		v.oversizeMsg = "File exceeds 100 MB; cannot load inline."
		return errBodyTooLarge
	}
	if !v.SetText(string(data)) {
		return errBodyTooLarge
	}
	return nil
}

func (v *RequestEditor) LoadFromFile(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		v.oversizeMsg = "Load failed: " + err.Error()
		return err
	}
	if fi.Size() > int64(RequestBodyMaxBytes) {
		v.oversizeMsg = "File exceeds 100 MB; cannot load inline."
		return errBodyTooLarge
	}
	data, err := os.ReadFile(path)
	if err != nil {
		v.oversizeMsg = "Load failed: " + err.Error()
		return err
	}
	if !v.SetText(string(data)) {
		return errBodyTooLarge
	}
	return nil
}

var errBodyTooLarge = errBody("request body exceeds 100 MB; load directly via the request's file source instead")

type errBody string

func (e errBody) Error() string { return string(e) }

func (v *RequestEditor) Append(s string) bool {
	if s == "" {
		return true
	}
	if len(v.text)+len(s) > RequestBodyMaxBytes {
		v.oversizeMsg = "Append rejected: would exceed 100 MB. Load from file instead."
		return false
	}
	startIdx := len(v.text)
	v.text = append(v.text, s...)
	if !v.crlf && strings.Contains(s, "\r\n") {
		v.crlf = true
	}
	v.invalidateRuneCaches()
	if last := len(v.chunkHeights) - 1; last >= 0 {
		v.chunkHeights[last] = 0
	}
	v.appendLineStartsFrom(startIdx)
	v.padChunkHeights()
	v.padWrapPlans()
	v.lastTotalH = 0
	return true
}

func (v *RequestEditor) eol() string {
	if v.crlf {
		return "\r\n"
	}
	return "\n"
}

func normalizeNewlines(s, eol string) string {
	if strings.IndexByte(s, '\r') < 0 && (eol == "\n" || strings.IndexByte(s, '\n') < 0) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + len(s)/16)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			b.WriteString(eol)
		case '\n':
			b.WriteString(eol)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (v *RequestEditor) editEventRange(r key.Range) (int, int, bool) {
	rs, re := r.Start, r.End
	if rs > re {
		rs, re = re, rs
	}
	if rs < 0 || rs == re {
		return 0, 0, false
	}
	if total := v.totalRunes(); re > total {
		re = total
		if rs >= re {
			return 0, 0, false
		}
	}
	ss, se := v.normSel()
	if v.byteToRune(ss) == rs && v.byteToRune(se) == re {
		return 0, 0, false
	}
	if v.imeSentSelValid {
		a, b := v.imeSentSel.Start, v.imeSentSel.End
		if a > b {
			a, b = b, a
		}
		if a == rs && b == re {
			return 0, 0, false
		}
	}
	return runeIdxToByte(v.text, rs), runeIdxToByte(v.text, re), true
}

func (v *RequestEditor) invalidateChunkHeightsFrom(pos int) {
	idx := sort.Search(len(v.lineStarts), func(i int) bool {
		return v.lineStarts[i] > pos
	}) - 1
	if idx < 0 {
		idx = 0
	}
	if idx < len(v.chunkHeights) {
		v.chunkHeights = v.chunkHeights[:idx]
	}
}

func (v *RequestEditor) invalidateWrapPlansFromBytePos(pos int) {
	idx := sort.Search(len(v.lineStarts), func(i int) bool {
		return v.lineStarts[i] > pos
	}) - 1
	if idx < 0 {
		idx = 0
	}
	if idx < len(v.wrapPlans) {
		v.wrapPlans = v.wrapPlans[:idx]
	}
}

func (v *RequestEditor) Insert(pos int, s string) {
	if s == "" {
		return
	}
	if len(v.text)+len(s) > RequestBodyMaxBytes {
		v.oversizeMsg = "Paste rejected: would exceed 100 MB. Load from file instead."
		return
	}
	if pos < 0 {
		pos = 0
	}
	if pos > len(v.text) {
		pos = len(v.text)
	}
	selBefore, endBefore := v.selStart, v.selEnd
	v.text = append(v.text[:pos], append([]byte(s), v.text[pos:]...)...)
	v.invalidateRuneCaches()

	shift := len(s)
	v.shiftRanges(pos, shift)
	v.shiftTokens(pos, shift)

	v.invalidateChunkHeightsFrom(pos)
	v.invalidateWrapPlansFromBytePos(pos)
	v.lineStartsInsert(pos, len(s))
	v.lineWStale = true
	v.padChunkHeights()
	v.padWrapPlans()
	v.lastTotalH = 0
	v.recordEdit(editOp{
		pos:       pos,
		deleted:   nil,
		inserted:  []byte(s),
		selBefore: selBefore,
		endBefore: endBefore,
		selAfter:  pos + len(s),
	})
}

func (v *RequestEditor) DeleteRange(start, end int) {
	if start > end {
		start, end = end, start
	}
	if start < 0 {
		start = 0
	}
	if end > len(v.text) {
		end = len(v.text)
	}
	if start == end {
		return
	}
	selBefore, endBefore := v.selStart, v.selEnd
	deletedCopy := make([]byte, end-start)
	copy(deletedCopy, v.text[start:end])
	v.text = append(v.text[:start], v.text[end:]...)
	v.invalidateRuneCaches()

	v.shiftRanges(end, -(end - start))
	v.shiftTokens(end, -(end - start))

	v.invalidateChunkHeightsFrom(start)
	v.invalidateWrapPlansFromBytePos(start)
	v.lineStartsDelete(start, end-start)
	v.lineWStale = true
	v.padChunkHeights()
	v.padWrapPlans()
	v.lastTotalH = 0
	v.recordEdit(editOp{
		pos:       start,
		deleted:   deletedCopy,
		inserted:  nil,
		selBefore: selBefore,
		endBefore: endBefore,
		selAfter:  start,
	})
}

func (v *RequestEditor) Replace(start, end int, s string) bool {
	if start > end {
		start, end = end, start
	}
	if start < 0 {
		start = 0
	}
	if end > len(v.text) {
		end = len(v.text)
	}
	if len(v.text)-(end-start)+len(s) > RequestBodyMaxBytes {
		v.oversizeMsg = "Paste rejected: would exceed 100 MB. Load from file instead."
		return false
	}
	selBefore, endBefore := v.selStart, v.selEnd
	var deletedCopy []byte
	if end > start {
		deletedCopy = make([]byte, end-start)
		copy(deletedCopy, v.text[start:end])
	}
	v.suppressHistory = true
	func() {
		defer func() { v.suppressHistory = false }()
		v.DeleteRange(start, end)
		v.Insert(start, s)
	}()
	if len(deletedCopy) == 0 && s == "" {
		return true
	}
	v.recordEdit(editOp{
		pos:       start,
		deleted:   deletedCopy,
		inserted:  []byte(s),
		selBefore: selBefore,
		endBefore: endBefore,
		selAfter:  start + len(s),
	})
	return true
}

func (v *RequestEditor) indentLines(start, end int, outdent bool) bool {
	blockStart, _ := v.sourceLineBoundsAt(start)
	last := end
	if end > start && v.text[end-1] == '\n' {
		last = end - 1
	}
	_, blockEnd := v.sourceLineBoundsAt(last)
	step := settings.JSONIndent
	if step < 1 {
		step = 2
	}
	out := make([]byte, 0, blockEnd-blockStart+16)
	newStart, newEnd := start, end
	for pos := blockStart; pos <= blockEnd; {
		lineEnd := pos
		for lineEnd < blockEnd && v.text[lineEnd] != '\n' {
			lineEnd++
		}
		line := v.text[pos:lineEnd]
		delta := 0
		switch {
		case !outdent:
			if len(line) > 0 {
				out = append(out, '\t')
				delta = 1
			}
		case len(line) > 0 && line[0] == '\t':
			line = line[1:]
			delta = -1
		default:
			n := 0
			for n < len(line) && n < step && line[n] == ' ' {
				n++
			}
			line = line[n:]
			delta = -n
		}
		out = append(out, line...)
		if delta > 0 {
			if start > pos {
				newStart += delta
			}
			if end > pos {
				newEnd += delta
			}
		} else if delta < 0 {
			newStart -= min(-delta, max(start-pos, 0))
			newEnd -= min(-delta, max(end-pos, 0))
		}
		if lineEnd >= blockEnd {
			break
		}
		out = append(out, '\n')
		pos = lineEnd + 1
	}
	if bytes.Equal(out, v.text[blockStart:blockEnd]) {
		return false
	}
	backward := v.selStart > v.selEnd
	if !v.Replace(blockStart, blockEnd, string(out)) {
		return false
	}
	if newEnd < newStart {
		newEnd = newStart
	}
	v.selStart, v.selEnd = newStart, newEnd
	if backward {
		v.selStart, v.selEnd = newEnd, newStart
	}
	return true
}

func (v *RequestEditor) recordEdit(op editOp) {
	v.dirty = true
	if v.suppressHistory {
		return
	}
	if n := len(v.undoStack); n > 0 && canMergeEdit(v.undoStack[n-1], op) {
		mergeEditInto(&v.undoStack[n-1], op)
	} else {
		v.undoStack = append(v.undoStack, op)
	}
	if len(v.undoStack) > requestEditorUndoLimit {
		v.undoStack = v.undoStack[len(v.undoStack)-requestEditorUndoLimit:]
	}
	v.redoStack = v.redoStack[:0]
}

func canMergeEdit(prev, op editOp) bool {
	prevIns := len(prev.inserted) > 0 && len(prev.deleted) == 0
	prevDel := len(prev.deleted) > 0 && len(prev.inserted) == 0
	opIns := len(op.inserted) > 0 && len(op.deleted) == 0
	opDel := len(op.deleted) > 0 && len(op.inserted) == 0

	noBreak := func(b []byte) bool {
		for _, c := range b {
			if c == '\n' || c == '\t' || c == ' ' {
				return false
			}
		}
		return true
	}

	switch {
	case prevIns && opIns:
		if !noBreak(prev.inserted) || !noBreak(op.inserted) {
			return false
		}
		return op.pos == prev.pos+len(prev.inserted)
	case prevDel && opDel:
		if !noBreak(prev.deleted) || !noBreak(op.deleted) {
			return false
		}
		if op.pos+len(op.deleted) == prev.pos {
			return true
		}
		if op.pos == prev.pos {
			return true
		}
	}
	return false
}

func mergeEditInto(prev *editOp, op editOp) {
	switch {
	case len(prev.inserted) > 0 && len(op.inserted) > 0:
		prev.inserted = append(prev.inserted, op.inserted...)
		prev.selAfter = op.selAfter
	case len(prev.deleted) > 0 && len(op.deleted) > 0:
		if op.pos+len(op.deleted) == prev.pos {
			prev.deleted = append(append([]byte{}, op.deleted...), prev.deleted...)
			prev.pos = op.pos
		} else {
			prev.deleted = append(prev.deleted, op.deleted...)
		}
		prev.selAfter = op.selAfter
	}
}

func (v *RequestEditor) Changed() bool {
	d := v.dirty
	v.dirty = false
	return d
}

func (v *RequestEditor) Undo() bool {
	if len(v.undoStack) == 0 {
		return false
	}
	op := v.undoStack[len(v.undoStack)-1]
	v.undoStack = v.undoStack[:len(v.undoStack)-1]
	v.suppressHistory = true
	func() {
		defer func() { v.suppressHistory = false }()
		if len(op.inserted) > 0 {
			v.DeleteRange(op.pos, op.pos+len(op.inserted))
		}
		if len(op.deleted) > 0 {
			v.Insert(op.pos, string(op.deleted))
		}
	}()
	v.selStart = op.selBefore
	v.selEnd = op.endBefore
	v.redoStack = append(v.redoStack, op)
	return true
}

func (v *RequestEditor) Redo() bool {
	if len(v.redoStack) == 0 {
		return false
	}
	op := v.redoStack[len(v.redoStack)-1]
	v.redoStack = v.redoStack[:len(v.redoStack)-1]
	v.suppressHistory = true
	func() {
		defer func() { v.suppressHistory = false }()
		if len(op.deleted) > 0 {
			v.DeleteRange(op.pos, op.pos+len(op.deleted))
		}
		if len(op.inserted) > 0 {
			v.Insert(op.pos, string(op.inserted))
		}
	}()
	caret := op.selAfter
	v.selStart = caret
	v.selEnd = caret
	v.undoStack = append(v.undoStack, op)
	return true
}

func autoSurroundPair(s string) (open, closing string, ok bool) {
	switch s {
	case "(", ")":
		return "(", ")", true
	case "[", "]":
		return "[", "]", true
	case "{", "}":
		return "{", "}", true
	case "<", ">":
		return "<", ">", true
	case "\"":
		return "\"", "\"", true
	case "'":
		return "'", "'", true
	case "`":
		return "`", "`", true
	}
	return "", "", false
}

func (v *RequestEditor) normSel() (int, int) {
	if v.selStart <= v.selEnd {
		return v.selStart, v.selEnd
	}
	return v.selEnd, v.selStart
}

func (v *RequestEditor) isASCIIOnly() bool {
	if !v.asciiKnown {
		v.asciiOnly = true
		for _, b := range v.text {
			if b >= 0x80 {
				v.asciiOnly = false
				break
			}
		}
		v.asciiKnown = true
	}
	return v.asciiOnly
}

func (v *RequestEditor) byteToRune(byteIdx int) int {
	if byteIdx > len(v.text) {
		byteIdx = len(v.text)
	}
	if v.isASCIIOnly() {
		return byteIdx
	}
	return byteToRuneIdx(v.text, byteIdx)
}

func (v *RequestEditor) totalRunes() int {
	if v.runesCacheDirty {
		if v.isASCIIOnly() {
			v.cachedTotalRunes = len(v.text)
		} else {
			v.cachedTotalRunes = utf8.RuneCount(v.text)
		}
		v.runesCacheDirty = false
	}
	return v.cachedTotalRunes
}

func (v *RequestEditor) invalidateRuneCaches() {
	v.textGen++
	v.noWrapCache.valid = false
	v.runesCacheDirty = true
	v.asciiKnown = false
	v.tokensDirty = true
	v.tokensChanged = time.Now()
}

const tokenizeDebounce = 40 * time.Millisecond

func (v *RequestEditor) pushIMEState(gtx layout.Context) {
	caretByte := v.selEnd
	const window = 256
	startByte := caretByte
	for steps := 0; steps < window && startByte > 0; steps++ {
		_, sz := utf8.DecodeLastRune(v.text[:startByte])
		if sz < 1 {
			sz = 1
		}
		startByte -= sz
	}
	endByte := caretByte
	for steps := 0; steps < window && endByte < len(v.text); steps++ {
		_, sz := utf8.DecodeRune(v.text[endByte:])
		if sz < 1 {
			sz = 1
		}
		endByte += sz
	}

	caretRune := v.byteToRune(caretByte)
	selStartRune := caretRune
	if v.selStart != v.selEnd {
		selStartRune = v.byteToRune(v.selStart)
	}

	gtx.Execute(key.SelectionCmd{
		Tag:   v,
		Range: key.Range{Start: selStartRune, End: caretRune},
	})
	v.imeSentSel = key.Range{Start: selStartRune, End: caretRune}
	v.imeSentSelValid = true

	startRune := caretRune - countRunesBetween(v.text, startByte, caretByte)
	if startRune < 0 {
		startRune = 0
	}
	endRune := caretRune + countRunesBetween(v.text, caretByte, endByte)
	total := v.totalRunes()
	if endRune > total {
		endRune = total
	}
	snip := key.Snippet{
		Range: key.Range{Start: startRune, End: endRune},
		Text:  string(v.text[startByte:endByte]),
	}
	if snip == v.imeSentSnippet {
		return
	}
	v.imeSentSnippet = snip
	gtx.Execute(key.SnippetCmd{Tag: v, Snippet: snip})
}

func countRunesBetween(text []byte, fromByte, toByte int) int {
	if toByte <= fromByte {
		return 0
	}
	if toByte > len(text) {
		toByte = len(text)
	}
	return utf8.RuneCount(text[fromByte:toByte])
}

func (v *RequestEditor) shiftRanges(from, delta int) {
	adjust := func(off int) int {
		if off >= from {
			return off + delta
		}
		if delta < 0 && off > from+delta {
			return from + delta
		}
		return off
	}
	v.selStart = adjust(v.selStart)
	v.selEnd = adjust(v.selEnd)
	if v.highlightEnd > 0 {
		v.highlightStart = adjust(v.highlightStart)
		v.highlightEnd = adjust(v.highlightEnd)
	}
	if v.selStart < 0 {
		v.selStart = 0
	}
	if v.selEnd < 0 {
		v.selEnd = 0
	}
	if v.selStart > len(v.text) {
		v.selStart = len(v.text)
	}
	if v.selEnd > len(v.text) {
		v.selEnd = len(v.text)
	}
}

func (v *RequestEditor) shiftTokens(from, delta int) {
	if delta == 0 || len(v.tokens) == 0 {
		return
	}
	adjustStart := func(off int) int {
		if off >= from {
			return off + delta
		}
		if delta < 0 && off > from+delta {
			return from + delta
		}
		return off
	}
	adjustEnd := func(off int) int {
		if delta > 0 {
			if off > from {
				return off + delta
			}
			return off
		}
		if off >= from {
			return off + delta
		}
		if off > from+delta {
			return from + delta
		}
		return off
	}
	n := len(v.text)
	w := 0
	for i := range v.tokens {
		s := adjustStart(int(v.tokens[i].Start))
		e := adjustEnd(int(v.tokens[i].End()))
		if s < 0 {
			s = 0
		}
		if e < s {
			e = s
		}
		if s > n {
			s = n
		}
		if e > n {
			e = n
		}
		if e <= s {
			continue
		}
		if e-s > maxShiftedTokenLen {
			e = s + maxShiftedTokenLen
		}
		v.tokens[w] = v.tokens[i]
		v.tokens[w].Start = int32(s)
		v.tokens[w].Len = uint16(e - s)
		w++
	}
	v.tokens = v.tokens[:w]
}

func (v *RequestEditor) SetCaret(start, end int) {
	if start < 0 {
		start = 0
	}
	if end < 0 {
		end = 0
	}
	if start > len(v.text) {
		start = len(v.text)
	}
	if end > len(v.text) {
		end = len(v.text)
	}
	v.highlightStart = start
	v.highlightEnd = end
	v.requestReveal(start, end)
}

func (v *RequestEditor) ensureLineStarts() {
	if len(v.lineStarts) == 0 {
		v.lineStarts = append(v.lineStarts, 0)
	}
}

func (v *RequestEditor) lineStartsInsert(pos, length int) {
	if length <= 0 {
		return
	}
	v.ensureLineStarts()
	idx := sort.SearchInts(v.lineStarts, pos+1)
	for i := idx; i < len(v.lineStarts); i++ {
		v.lineStarts[i] += length
	}
	var newStarts []int
	end := pos + length
	for i := pos; i < end; i++ {
		if v.text[i] == '\n' && i+1 <= len(v.text) {
			newStarts = append(newStarts, i+1)
		}
	}
	if len(newStarts) == 0 {
		return
	}
	tail := append([]int{}, v.lineStarts[idx:]...)
	v.lineStarts = append(v.lineStarts[:idx], newStarts...)
	v.lineStarts = append(v.lineStarts, tail...)
}

func (v *RequestEditor) lineStartsDelete(start, length int) {
	if length <= 0 {
		return
	}
	end := start + length
	lo := sort.SearchInts(v.lineStarts, start+1)
	hi := sort.SearchInts(v.lineStarts, end+1)
	for i := hi; i < len(v.lineStarts); i++ {
		v.lineStarts[i] -= length
	}
	if hi > lo {
		v.lineStarts = append(v.lineStarts[:lo], v.lineStarts[hi:]...)
	}
}

type RequestEditorStyle struct {
	Viewer         *RequestEditor
	Shaper         *text.Shaper
	Font           font.Font
	TextSize       unit.Sp
	Color          color.NRGBA
	Background     color.NRGBA
	SelectionColor color.NRGBA
	Wrap           bool
	ReadOnly       bool
	Padding        unit.Dp
	Env            map[string]string

	Lang syntax.Lang

	Syntax       theme.SyntaxPalette
	BracketCycle bool
}

func (s RequestEditorStyle) Layout(gtx layout.Context) layout.Dimensions {
	v := s.Viewer
	v.ensureLineStarts()

	size := gtx.Constraints.Max
	if size.X <= 0 || size.Y <= 0 {
		event.Op(gtx.Ops, v)

		pointer.CursorDefault.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	}

	pad := 0
	if s.Padding > 0 {
		pad = gtx.Dp(s.Padding)
	}
	if pad*2 >= size.X || pad*2 >= size.Y {
		pad = 0
	}
	innerW := size.X - 2*pad
	innerH := size.Y - 2*pad

	v.layoutShaper = s.Shaper
	v.layoutFont = s.Font
	v.layoutSize = s.TextSize
	v.layoutInnerW = innerW

	lineHeight := gtx.Sp(s.TextSize) * 7 / 5
	if lineHeight <= 0 {
		lineHeight = 14
	}
	v.lastLineHeight = lineHeight
	v.lastViewportH = innerH

	textColorMacro := op.Record(gtx.Ops)
	paint.ColorOp{Color: s.Color}.Add(gtx.Ops)
	textColor := textColorMacro.Stop()

	charAdv := measureCharAdvance(s.Shaper, s.Font, s.TextSize, gtx)
	v.lastCharAdv = charAdv
	exactLineH := measureLineHeight(s.Shaper, s.Font, s.TextSize, textColor, gtx)
	if exactLineH <= 0 {
		exactLineH = lineHeight
	}
	v.lastLineHeight = exactLineH
	v.descOvershoot = measureDescentOvershoot(s.Shaper, s.Font, s.TextSize, gtx)
	v.lineBox = measureLineBox(s.Shaper, s.Font, s.TextSize, gtx)
	v.monoAdvance = measureMonoAdvance(s.Shaper, s.Font, s.TextSize, gtx)

	if s.Wrap != v.chunkHeightsWrap || (s.Wrap && v.chunkHeightsWidth != innerW) {
		wasAtBottom := v.lastTotalH > 0 && v.scrollY > 0 && v.scrollY >= v.lastTotalH-innerH-exactLineH
		if !v.anchorValid {
			v.anchorByte, v.anchorFrac = v.anchorByteForScroll(exactLineH, charAdv, v.chunkHeightsWidth, v.chunkHeightsWrap)
			v.anchorValid = true
		}
		v.invalidateChunkHeights()
		v.chunkHeightsWrap = s.Wrap
		v.chunkHeightsWidth = innerW
		v.maxLineWidth = 0
		v.scrollX = 0
		v.invalidateAllWrapPlans()
		v.padChunkHeights()
		if wasAtBottom {
			v.padWrapPlans()
			v.measureTailChunks(gtx, exactLineH, lineHeight, innerW, innerH, s.Wrap)
		} else {
			v.scrollY = v.scrollYForByte(v.anchorByte, exactLineH, charAdv, innerW, s.Wrap) + v.anchorFrac
		}
		v.stickBottom = wasAtBottom
		v.geoFrame = true
	}
	v.padChunkHeights()
	v.padWrapPlans()

	totalH := 0
	for i, h := range v.chunkHeights {
		if h <= 0 {
			h = v.estimateChunkHeight(i, exactLineH, charAdv, innerW, s.Wrap)
			v.chunkHeights[i] = h
		}
		totalH += h
	}
	if totalH < innerH {
		totalH = innerH
	}
	v.lastTotalH = totalH
	if v.stickBottom {
		v.scrollY = totalH - innerH
		if v.scrollY < 0 {
			v.scrollY = 0
		}
	}

	maxY := totalH - innerH
	if maxY < 0 {
		maxY = 0
	}
	sdist := v.Scroller.Update(
		gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical,
		pointer.ScrollRange{},
		pointer.ScrollRange{Min: -v.scrollY, Max: maxY - v.scrollY},
	)
	v.scrollY += sdist
	if sdist != 0 {
		v.stickBottom = false
		v.anchorValid = false
	}

	if !s.Wrap {
		maxX := v.maxLineWidth - innerW
		if maxX < 0 {
			maxX = 0
		}
		sxdist := v.ScrollerH.Update(
			gtx.Metric, gtx.Source, gtx.Now, gesture.Horizontal,
			pointer.ScrollRange{Min: -v.scrollX, Max: maxX - v.scrollX},
			pointer.ScrollRange{},
		)
		v.scrollX += sxdist
		if v.scrollX > maxX {
			v.scrollX = maxX
		}
	} else {
		v.scrollX = 0
	}
	v.clampScroll()

	firstLine, accumY := v.firstChunkAtFn(v.scrollY, exactLineH, charAdv, innerW, s.Wrap)
	v.frameLineW = 0

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()

	pointer.CursorText.Add(gtx.Ops)
	v.Scroller.Add(gtx.Ops)
	if !s.Wrap {
		v.ScrollerH.Add(gtx.Ops)
	}
	v.Click.Add(gtx.Ops)
	event.Op(gtx.Ops, v)
	event.Op(gtx.Ops, &v.ctxTag)
	key.InputHintOp{Tag: v, Hint: key.HintText}.Add(gtx.Ops)

	if pad > 0 {
		padTr := op.Offset(image.Pt(pad, pad)).Push(gtx.Ops)
		defer padTr.Pop()
	}

	hasSel := v.selStart != v.selEnd
	hasHL := v.highlightEnd > v.highlightStart

	for {
		ev, ok := v.Click.Update(gtx.Source)
		if !ok {
			break
		}
		if ev.Kind != gesture.KindPress {
			continue
		}
		off := v.coordToByteOffset(gtx, ev.Position.X-pad, ev.Position.Y-pad, charAdv, exactLineH, innerW, s.Wrap)
		gtx.Execute(key.FocusCmd{Tag: v})
		v.imeEchoPending = false
		clicks := v.resolveClickCount(gtx.Now, ev.Time, ev.Position)
		switch {
		case clicks >= 4:
			v.selStart, v.selEnd = 0, v.Len()
			v.dragActive = false
		case clicks == 3:
			v.selStart, v.selEnd = v.sourceLineBoundsAt(off)
			v.dragActive = false
		case clicks == 2:
			v.selStart, v.selEnd = v.wordBoundsAt(off)
			v.dragActive = false
		case ev.Modifiers&key.ModShift != 0:
			v.selEnd = off
			v.dragActive = true
			v.dragPos = ev.Position
			v.dragPosValid = true
		default:
			v.selStart = off
			v.selEnd = off
			v.dragActive = true
			v.dragPos = ev.Position
			v.dragPosValid = true
		}
		hasSel = v.selStart != v.selEnd
		v.blinkStart = gtx.Now
		v.pushIMEState(gtx)
	}

	if v.pumpContextPress(gtx, v, pad, charAdv, exactLineH, innerW, s.Wrap) {
		hasSel = v.selStart != v.selEnd
		v.blinkStart = gtx.Now
		v.pushIMEState(gtx)
	}

	if _, released := v.pumpSelectionDrag(gtx, v); released {
		v.pushIMEState(gtx)
	}
	if v.applyDragScroll(gtx, size, pad, charAdv, exactLineH, innerW, s.Wrap) {
		hasSel = v.selStart != v.selEnd
	}

	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: v},
			transfer.TargetFilter{Target: v, Type: "application/text"},
			key.Filter{Focus: v, Name: key.NameDeleteBackward, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameDeleteForward, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameReturn, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameEnter, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameTab, Optional: key.ModShift},
			key.Filter{Focus: v, Name: "V", Required: key.ModShortcut},
			key.Filter{Focus: v, Name: "X", Required: key.ModShortcut},
		)
		if !ok {
			break
		}
		v.blinkStart = gtx.Now
		switch ke := ev.(type) {
		case key.FocusEvent:
			if ke.Focus {
				gtx.Execute(key.SoftKeyboardCmd{Show: true})
				v.pushIMEState(gtx)
			} else {
				v.imeStart, v.imeEnd = 0, 0
				v.imeSentSnippet = key.Snippet{}
				v.imeSentSelValid = false
				v.imeEchoPending = false
				if !gtx.Focused(v) {
					v.collapseSelection()
				}
			}
		case key.EditEvent:
			v.imeEchoPending = false
			typed := normalizeNewlines(ke.Text, v.eol())
			start, end := v.normSel()
			rangeStart, rangeEnd, explicit := v.editEventRange(ke.Range)
			if explicit {
				start, end = rangeStart, rangeEnd
			}
			if open, closing, ok := autoSurroundPair(typed); ok && start != end && !explicit {
				backward := v.selStart > v.selEnd
				sel := string(v.text[start:end])
				if v.Replace(start, end, open+sel+closing) {
					v.selStart, v.selEnd = start+len(open), end+len(open)
					if backward {
						v.selStart, v.selEnd = v.selEnd, v.selStart
					}
					v.imeEchoRune = v.byteToRune(start) + utf8.RuneCountInString(ke.Text)
					v.imeEchoPending = true
					v.imeStart, v.imeEnd = 0, 0
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			} else {
				echoRune := v.byteToRune(start) + utf8.RuneCountInString(ke.Text)
				if v.Replace(start, end, typed) {
					caret := start + len(typed)
					v.selStart = caret
					v.selEnd = caret
					if typed != ke.Text {
						v.imeEchoRune = echoRune
						v.imeEchoPending = true
					}
					v.imeStart, v.imeEnd = 0, 0
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			}
		case key.SnippetEvent:
			v.imeStart = runeIdxToByte(v.text, ke.Start)
			v.imeEnd = runeIdxToByte(v.text, ke.End)
		case key.SelectionEvent:
			if v.imeEchoPending {
				v.imeEchoPending = false
				if ke.Start == v.imeEchoRune && ke.End == v.imeEchoRune {
					continue
				}
			}
			startB := v.snapCRLF(runeIdxToByte(v.text, ke.Start))
			endB := v.snapCRLF(runeIdxToByte(v.text, ke.End))
			v.selStart = startB
			v.selEnd = endB
			v.ensureCaretVisible()
		case transfer.DataEvent:
			v.imeEchoPending = false
			rd := ke.Open()
			data, err := io.ReadAll(rd)
			_ = rd.Close()
			if err == nil && len(data) > 0 {
				pasted := normalizeNewlines(string(data), v.eol())
				start, end := v.normSel()
				if v.Replace(start, end, pasted) {
					caret := start + len(pasted)
					v.selStart = caret
					v.selEnd = caret
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			}
		case key.Event:
			if ke.State != key.Press {
				continue
			}
			v.imeEchoPending = false
			switch ke.Name {
			case key.NameDeleteBackward:
				if v.selStart != v.selEnd {
					start, end := v.normSel()
					v.DeleteRange(start, end)
					v.selStart = start
					v.selEnd = start
				} else if v.selEnd > 0 {
					prev := v.charLeft(v.selEnd)
					if ke.Modifiers.Contain(key.ModShortcut) {
						prev = v.wordLeft(v.selEnd)
					}
					v.DeleteRange(prev, v.selEnd)
					v.selStart = prev
					v.selEnd = prev
				}
				v.ensureCaretVisible()
				v.pushIMEState(gtx)
			case key.NameDeleteForward:
				if v.selStart != v.selEnd {
					start, end := v.normSel()
					v.DeleteRange(start, end)
					v.selStart = start
					v.selEnd = start
				} else if v.selEnd < len(v.text) {
					next := v.charRight(v.selEnd)
					if ke.Modifiers.Contain(key.ModShortcut) {
						next = v.wordRight(v.selEnd)
					}
					v.DeleteRange(v.selEnd, next)
				}
				v.ensureCaretVisible()
				v.pushIMEState(gtx)
			case key.NameReturn, key.NameEnter:
				start, end := v.normSel()
				if eol := v.eol(); v.Replace(start, end, eol) {
					caret := start + len(eol)
					v.selStart = caret
					v.selEnd = caret
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			case key.NameTab:
				start, end := v.normSel()
				if outdent := ke.Modifiers.Contain(key.ModShift); outdent || bytes.IndexByte(v.text[start:end], '\n') >= 0 {
					if v.indentLines(start, end, outdent) {
						v.ensureCaretVisible()
						v.pushIMEState(gtx)
					}
				} else if v.Replace(start, end, "\t") {
					caret := start + 1
					v.selStart = caret
					v.selEnd = caret
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			case "V":
				gtx.Execute(clipboard.ReadCmd{Tag: v})
			case "X":
				if sel := v.SelectedText(); sel != "" {
					gtx.Execute(clipboard.WriteCmd{
						Type: "application/text",
						Data: io.NopCloser(strings.NewReader(sel)),
					})
					start, end := v.normSel()
					v.DeleteRange(start, end)
					v.selStart = start
					v.selEnd = start
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			}
		}
		hasSel = v.selStart != v.selEnd
	}

	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: v, Name: "A", Required: key.ModShortcut},
			key.Filter{Focus: v, Name: "C", Required: key.ModShortcut},
			key.Filter{Focus: v, Name: "Z", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Focus: v, Name: "Y", Required: key.ModShortcut},
			key.Filter{Focus: v, Name: key.NameLeftArrow, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameRightArrow, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameUpArrow, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NameHome, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NameEnd, Optional: key.ModShortcut | key.ModShift},
			key.Filter{Focus: v, Name: key.NamePageUp, Optional: key.ModShift},
			key.Filter{Focus: v, Name: key.NamePageDown, Optional: key.ModShift},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		v.blinkStart = gtx.Now
		extend := ke.Modifiers.Contain(key.ModShift)
		wordwise := ke.Modifiers.Contain(key.ModShortcut)
		switch ke.Name {
		case "A":
			v.SelectAll()
		case "C":
			if sel := v.SelectedText(); sel != "" {
				gtx.Execute(clipboard.WriteCmd{
					Type: "application/text",
					Data: io.NopCloser(strings.NewReader(sel)),
				})
			}
		case "Z":
			if ke.Modifiers.Contain(key.ModShift) {
				if v.Redo() {
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			} else {
				if v.Undo() {
					v.ensureCaretVisible()
					v.pushIMEState(gtx)
				}
			}
		case "Y":
			if v.Redo() {
				v.ensureCaretVisible()
				v.pushIMEState(gtx)
			}
		case key.NameLeftArrow:
			pos := v.selEnd
			if !extend && v.selStart != v.selEnd && !wordwise {
				if v.selStart < v.selEnd {
					pos = v.selStart
				} else {
					pos = v.selEnd
				}
			} else if wordwise {
				pos = v.wordLeft(pos)
			} else {
				pos = v.charLeft(pos)
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		case key.NameRightArrow:
			pos := v.selEnd
			if !extend && v.selStart != v.selEnd && !wordwise {
				if v.selStart > v.selEnd {
					pos = v.selStart
				} else {
					pos = v.selEnd
				}
			} else if wordwise {
				pos = v.wordRight(pos)
			} else {
				pos = v.charRight(pos)
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		case key.NameUpArrow:
			if s.Wrap {
				prefX := v.visualXAt(v.selEnd, gtx, innerW)
				v.moveCaret(v.wrapLineMoveX(v.selEnd, prefX, -1, gtx, innerW), extend)
			} else {
				col := v.columnAt(v.selEnd)
				v.moveCaret(v.lineUp(v.selEnd, col), extend)
			}
			v.ensureCaretVisible()
		case key.NameDownArrow:
			if s.Wrap {
				prefX := v.visualXAt(v.selEnd, gtx, innerW)
				v.moveCaret(v.wrapLineMoveX(v.selEnd, prefX, +1, gtx, innerW), extend)
			} else {
				col := v.columnAt(v.selEnd)
				v.moveCaret(v.lineDown(v.selEnd, col), extend)
			}
			v.ensureCaretVisible()
		case key.NameHome:
			if wordwise {
				v.moveCaret(0, extend)
			} else {
				lineStart, _ := v.sourceLineBoundsAt(v.selEnd)
				v.moveCaret(lineStart, extend)
			}
			v.ensureCaretVisible()
		case key.NameEnd:
			if wordwise {
				v.moveCaret(len(v.text), extend)
			} else {
				_, lineEnd := v.sourceLineBoundsAt(v.selEnd)
				v.moveCaret(lineEnd, extend)
			}
			v.ensureCaretVisible()
		case key.NamePageUp:
			lines := 1
			if v.lastLineHeight > 0 && v.lastViewportH > 0 {
				lines = v.lastViewportH / v.lastLineHeight
				if lines < 1 {
					lines = 1
				}
			}
			pos := v.selEnd
			if s.Wrap {
				prefX := v.visualXAt(pos, gtx, innerW)
				for i := 0; i < lines; i++ {
					newPos := v.wrapLineMoveX(pos, prefX, -1, gtx, innerW)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			} else {
				col := v.columnAt(pos)
				for i := 0; i < lines; i++ {
					newPos := v.lineUp(pos, col)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		case key.NamePageDown:
			lines := 1
			if v.lastLineHeight > 0 && v.lastViewportH > 0 {
				lines = v.lastViewportH / v.lastLineHeight
				if lines < 1 {
					lines = 1
				}
			}
			pos := v.selEnd
			if s.Wrap {
				prefX := v.visualXAt(pos, gtx, innerW)
				for i := 0; i < lines; i++ {
					newPos := v.wrapLineMoveX(pos, prefX, +1, gtx, innerW)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			} else {
				col := v.columnAt(pos)
				for i := 0; i < lines; i++ {
					newPos := v.lineDown(pos, col)
					if newPos == pos {
						break
					}
					pos = newPos
				}
			}
			v.moveCaret(pos, extend)
			v.ensureCaretVisible()
		}
		hasSel = v.selStart != v.selEnd
		v.pushIMEState(gtx)
	}
	if v.dirty {
		gtx.Execute(op.InvalidateCmd{})
	}

	const blinkPeriod = 500 * time.Millisecond
	const blinkSolid = blinkPeriod
	caretFocused := gtx.Focused(v) && v.selStart == v.selEnd && !s.ReadOnly
	caretShow := caretFocused
	if caretFocused {
		elapsed := gtx.Now.Sub(v.blinkStart)
		if elapsed < blinkSolid {
			gtx.Execute(op.InvalidateCmd{At: v.blinkStart.Add(blinkSolid)})
		} else {
			rem := elapsed - blinkSolid
			phase := rem / blinkPeriod
			caretShow = phase%2 == 0
			next := v.blinkStart.Add(blinkSolid + (phase+1)*blinkPeriod)
			gtx.Execute(op.InvalidateCmd{At: next})
		}
	}

	tokenizing := s.Lang != syntax.LangPlain && len(v.text) <= settings.SyntaxHighlightMaxMB*1024*1024
	if tokenizing {
		langChanged := s.Lang != v.tokensLang
		sizeChanged := len(v.text) != v.tokensTxt
		needsTokens := v.tokens == nil
		switch {
		case langChanged || needsTokens:
			v.tokens = syntax.Tokenize(s.Lang, v.text)
			v.tokensLang = s.Lang
			v.tokensTxt = len(v.text)
			v.tokensDirty = false
		case v.tokensDirty || sizeChanged:
			if !v.tokensDirty {
				v.tokensDirty = true
				v.tokensChanged = time.Now()
			}
			if len(v.text) <= requestEditorSyncTokenizeMaxBytes || time.Since(v.tokensChanged) >= tokenizeDebounce {
				v.tokens = syntax.Tokenize(s.Lang, v.text)
				v.tokensTxt = len(v.text)
				v.tokensDirty = false
			} else {
				gtx.Execute(op.InvalidateCmd{At: v.tokensChanged.Add(tokenizeDebounce)})
			}
		}
	} else if v.tokens != nil {
		v.tokens = nil
		v.tokensLang = syntax.LangPlain
		v.tokensTxt = 0
	}

	v.applyReveal(gtx, charAdv, exactLineH, innerW, innerH, s.Wrap)

	firstLine, accumY = v.firstChunkAtFn(v.scrollY, exactLineH, charAdv, innerW, s.Wrap)
	yOff := accumY - v.scrollY
	for line := firstLine; line < len(v.lineStarts); line++ {
		if yOff >= innerH {
			break
		}
		start, end := v.lineBounds(line)

		if s.Wrap && end-start >= longLineThresholdBytes {
			plan := v.ensureWrapPlan(line, start, end, s.Shaper, s.Font, s.TextSize, gtx, innerW, exactLineH)
			v.chunkHeights[line] = plan.height
			for subIdx := 0; subIdx < len(plan.starts); subIdx++ {
				subH := plan.subLines[subIdx] * exactLineH
				if yOff+subH > 0 && yOff < innerH {
					subAbsStart := start + plan.starts[subIdx]
					var subAbsEnd int
					if subIdx+1 < len(plan.starts) {
						subAbsEnd = start + plan.starts[subIdx+1]
					} else {
						subAbsEnd = end
					}
					v.paintChunk(gtx, s, subAbsStart, subAbsEnd, subH, yOff, charAdv, exactLineH, innerW, lineHeight, textColor, tokenizing, hasHL, hasSel, caretShow)
				}
				yOff += subH
			}
			continue
		}

		chunkH := v.chunkHeights[line]
		if chunkH == 0 {
			chunkH = v.estimateChunkHeight(line, exactLineH, charAdv, innerW, s.Wrap)
		}
		if yOff+chunkH <= 0 {
			yOff += chunkH
			continue
		}
		actualH := v.paintChunk(gtx, s, start, end, chunkH, yOff, charAdv, exactLineH, innerW, lineHeight, textColor, tokenizing, hasHL, hasSel, caretShow)
		v.chunkHeights[line] = actualH
		yOff += actualH
	}

	if v.geoFrame {
		v.geoFrame = false
	} else if !v.anchorValid || v.scrollY != v.prevFrameScrY {
		v.anchorByte, v.anchorFrac = v.anchorByteForScroll(exactLineH, charAdv, innerW, s.Wrap)
		v.anchorValid = true
	}
	v.prevFrameScrY = v.scrollY
	if !s.Wrap {
		v.settleLineWidth(innerW)
	}

	return layout.Dimensions{Size: size}
}

func (v *RequestEditor) paintChunk(
	gtx layout.Context,
	s RequestEditorStyle,
	absStart, absEnd int,
	chunkH, yOff int,
	charAdv fixed.Int26_6,
	exactLineH, innerW, lineHeight int,
	textColor op.CallOp,
	tokenizing bool,
	hasHL, hasSel, caretShow bool,
) int {
	varScan := len(v.text) <= requestEditorVarScanCutoff

	var glyphs []widgets.WrapGlyph
	if s.Wrap && absEnd > absStart && v.needsEditorChunkGlyphs(absStart, absEnd, hasHL, hasSel, caretShow, varScan) {
		v.paintScratch = widgets.ShapeChunkForWrapInto(v.paintScratch, s.Shaper, s.Font, s.TextSize, gtx, v.text[absStart:absEnd], innerW)
		glyphs = v.paintScratch
	}

	if len(v.searchSpans) > 0 {
		i := sort.Search(len(v.searchSpans), func(i int) bool { return v.searchSpans[i].end > absStart })
		for ; i < len(v.searchSpans); i++ {
			m := v.searchSpans[i]
			if m.start >= absEnd {
				break
			}
			if hasHL && m.start == v.highlightStart && m.end == v.highlightEnd {
				continue
			}
			col := theme.SearchFill(v.tokenColorAt(m.start, s.Syntax, s.BracketCycle, s.Color), s.Background, false)
			v.paintHighlight(gtx, absStart, absEnd, chunkH, yOff, charAdv, s.Wrap, innerW, col, m.start, m.end, glyphs)
		}
	}

	if hasHL && v.highlightEnd > absStart && v.highlightStart < absEnd {
		col := theme.SearchFill(v.tokenColorAt(v.highlightStart, s.Syntax, s.BracketCycle, s.Color), s.Background, true)
		v.paintHighlight(gtx, absStart, absEnd, chunkH, yOff, charAdv, s.Wrap, innerW, col, v.highlightStart, v.highlightEnd, glyphs)
	}

	if caretShow && v.selEnd >= absStart && v.selEnd <= absEnd {
		v.paintCaret(gtx, absStart, absEnd, yOff, charAdv, exactLineH, s.Wrap, innerW, s.Color, glyphs)
	}
	if hasSel {
		selS, selE := v.selStart, v.selEnd
		if selS > selE {
			selS, selE = selE, selS
		}
		if selE > absStart && selS < absEnd {
			v.paintHighlight(gtx, absStart, absEnd, chunkH, yOff, charAdv, s.Wrap, innerW, s.SelectionColor, selS, selE, glyphs)
		}
	}

	if varScan {
		v.paintVarHighlights(gtx, absStart, absEnd, chunkH, yOff, charAdv, exactLineH, s.Wrap, innerW, s.Env, glyphs)
	}

	paintStart, paintEnd, xOff, totalCols := absStart, absEnd, 0, 0
	if !s.Wrap {
		paintStart, paintEnd, xOff, totalCols = v.noWrapPaintWindow(absStart, absEnd, innerW, charAdv)
	}

	tr := op.Offset(image.Pt(xOff-v.scrollX, yOff)).Push(gtx.Ops)
	labelGtx := gtx
	labelGtx.Constraints.Min = image.Point{}
	if s.Wrap {
		labelGtx.Constraints.Max.X = innerW
	} else {
		labelGtx.Constraints.Max.X = 1 << 24
	}
	labelGtx.Constraints.Max.Y = 1 << 24
	chunkText := string(v.text[paintStart:paintEnd])
	var spans []widgets.ColoredSpan
	if tokenizing && len(v.tokens) > 0 {
		spans = v.spansForChunk(paintStart, paintEnd, s.Syntax, s.BracketCycle)
		if varScan {
			spans = clipSpansToVars(spans, v.text[paintStart:paintEnd])
		}
	}
	dims := widgets.PaintColoredText(labelGtx, s.Shaper, s.Font, s.TextSize, chunkText, spans, s.Color, s.Wrap, innerW)
	tr.Pop()

	if !s.Wrap {
		lineW := dims.Size.X + xOff
		if totalCols > 0 {
			lineW = colPx(charAdv, totalCols)
		}
		if lineW > v.maxLineWidth {
			v.maxLineWidth = lineW
		}
		if lineW > v.frameLineW {
			v.frameLineW = lineW
		}
	}

	actualH := dims.Size.Y
	if actualH <= 0 {
		actualH = lineHeight
	}
	return actualH
}

func (v *RequestEditor) needsEditorChunkGlyphs(chunkStart, chunkEnd int, hasHL, hasSel, caretShow, varScan bool) bool {
	if caretShow && v.selEnd >= chunkStart && v.selEnd <= chunkEnd {
		return true
	}
	if varScan && bytes.Contains(v.text[chunkStart:chunkEnd], twoBraces) {
		return true
	}
	return v.needsChunkGlyphs(chunkStart, chunkEnd, hasHL, hasSel)
}

var twoBraces = []byte("{{")

type requestVarClickTag struct {
	ed    *RequestEditor
	start int
}

func (v *RequestEditor) paintVarHighlights(
	gtx layout.Context,
	chunkStart, chunkEnd int,
	chunkH, yOff int,
	advance fixed.Int26_6,
	exactLineH int,
	wrap bool,
	viewportW int,
	env map[string]string,
	glyphs []widgets.WrapGlyph,
) {
	if advance <= 0 || chunkEnd <= chunkStart {
		return
	}
	if chunkH < exactLineH {
		chunkH = exactLineH
	}
	chunkBottom := yOff + chunkH
	chunkText := v.text[chunkStart:chunkEnd]
	if !bytesContainsTwoBraces(chunkText) {
		return
	}
	cornerR := gtx.Dp(unit.Dp(3))
	var segs []image.Rectangle

	idx := 0
	for idx < len(chunkText) {
		s, e, ok := widgets.FindVar(chunkText, idx)
		if !ok {
			break
		}
		name := strings.TrimSpace(string(chunkText[s+2 : e-2]))
		bgColor := theme.VarMissing
		if _, ok := env[name]; (ok && len(env) > 0) || faker.IsDynamic(name) {
			bgColor = theme.VarFound
		}

		segs = segs[:0]
		if !wrap {
			startRune := byteToRuneIdx(chunkText, s)
			endRune := byteToRuneIdx(chunkText, e)
			x1 := v.colX(advance, startRune)
			x2 := v.colX(advance, endRune)
			segs = append(segs, image.Rect(x1, yOff, x2, chunkBottom))
		} else {
			startX, startLine := widgets.CaretXYInWrap(glyphs, s)
			endX, endLine := widgets.CaretXYInWrap(glyphs, e)
			for ln := startLine; ln <= endLine; ln++ {
				x1 := 0
				x2 := endX
				if ln == startLine {
					x1 = startX
				}
				if ln != endLine {
					x2 = wrapSubLineEndX(glyphs, ln, viewportW)
				}
				if x2 <= x1 {
					continue
				}
				y := yOff + ln*exactLineH
				bottom := y + exactLineH
				if y+2*exactLineH > chunkBottom {
					bottom = chunkBottom
				}
				segs = append(segs, image.Rect(x1, y, x2, bottom))
			}
		}
		for _, r := range segs {
			paint.FillShape(gtx.Ops, bgColor, clip.UniformRRect(r, cornerR).Op(gtx.Ops))
		}

		if faker.IsDynamic(name) || len(segs) == 0 {
			idx = e
			continue
		}
		chipStart := chunkStart + s
		chipEnd := chunkStart + e
		tag := requestVarClickTag{ed: v, start: chipStart}
		for _, r := range segs {
			stack := clip.Rect(r).Push(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			event.Op(gtx.Ops, tag)
			stack.Pop()
		}
		v.processVarChipEvents(gtx, tag, segs[0], name, chipStart, chipEnd)
		widgets.ConfirmVarHover(v, chipStart)

		idx = e
	}
}

func (v *RequestEditor) processVarChipEvents(
	gtx layout.Context,
	tag requestVarClickTag,
	rect image.Rectangle,
	name string,
	chipStart, chipEnd int,
) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: tag,
			Kinds:  pointer.Press | pointer.Enter | pointer.Leave,
		})
		if !ok {
			return
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			if !pe.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			originX := widgets.GlobalPointerPos.X - pe.Position.X
			originY := widgets.GlobalPointerPos.Y - pe.Position.Y
			widgets.GlobalVarClick = &widgets.VarHoverState{
				Name:   name,
				Pos:    f32.Pt(originX+float32(rect.Min.X), originY+float32(rect.Max.Y)),
				Editor: v,
				Range:  struct{ Start, End int }{chipStart, chipEnd},
			}
		case pointer.Enter:
			originX := widgets.GlobalPointerPos.X - pe.Position.X
			originY := widgets.GlobalPointerPos.Y - pe.Position.Y
			widgets.GlobalVarHover = &widgets.VarHoverState{
				Name:    name,
				Pos:     f32.Pt(originX+float32(rect.Min.X), originY+float32(rect.Max.Y)),
				Editor:  v,
				Range:   struct{ Start, End int }{chipStart, chipEnd},
				Tracked: true,
			}
		case pointer.Leave:
			if widgets.GlobalVarHover != nil &&
				widgets.GlobalVarHover.Editor == v &&
				widgets.GlobalVarHover.Range.Start == chipStart {
				widgets.GlobalVarHover = nil
			}
		}
	}
}

func bytesIndex(b []byte, sub string) int {
	if len(sub) == 0 {
		return 0
	}
	return bytes.Index(b, []byte(sub))
}

func bytesContainsTwoBraces(b []byte) bool {
	return bytes.Contains(b, twoBraces)
}

func (v *RequestEditor) paintCaret(
	gtx layout.Context,
	chunkStart, chunkEnd int,
	yOff int,
	advance fixed.Int26_6,
	exactLineH int,
	wrap bool,
	viewportW int,
	col color.NRGBA,
	glyphs []widgets.WrapGlyph,
) {
	if advance <= 0 {
		return
	}
	caretByte := v.selEnd - chunkStart
	if caretByte < 0 {
		caretByte = 0
	}

	var x, y int
	if !wrap {
		chunkText := v.text[chunkStart:chunkEnd]
		caretRune := byteToRuneIdx(chunkText, caretByte)
		x = v.colX(advance, caretRune)
		y = yOff
	} else {
		xPx, subLine := widgets.CaretXYInWrap(glyphs, caretByte)
		x = xPx
		y = yOff + subLine*exactLineH
	}
	caretW := gtx.Dp(unit.Dp(1))
	if caretW < 1 {
		caretW = 1
	}
	rect := image.Rect(x, y, x+caretW, y+exactLineH)
	paint.FillShape(gtx.Ops, col, clip.Rect(rect).Op())
}
