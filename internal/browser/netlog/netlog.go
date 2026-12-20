package netlog

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"sync"

	"rete/internal/persist"
	"rete/pkg/har"
)

const (
	MaxEntries    = 5000
	logTrimChunk  = 500
	MaxBodyBytes  = 2 << 20
	logBodyBudget = 192 << 20
)

var (
	journalMaxLen = 64 << 20
	openJournal   = func(path string) (io.ReadCloser, error) { return os.Open(path) }
)

type Log struct {
	mu       sync.Mutex
	path     string
	entries  []har.Entry
	ids      []uint64
	saved    []bool
	index    map[uint64]int
	nextID   uint64
	epoch    uint64
	shift    int
	changed  map[int]struct{}
	bodySize int64
	stripAt  int
	file     *os.File
	paused   bool
	loaded   bool
	ready    chan struct{}
	clears   uint64
	onChange func()
}

func New(path string) *Log {
	return &Log{path: path, index: make(map[uint64]int), changed: make(map[int]struct{}), nextID: 1, ready: make(chan struct{})}
}

func (l *Log) WaitLoaded() { <-l.ready }

func (l *Log) OnChange(fn func()) {
	l.mu.Lock()
	l.onChange = fn
	l.mu.Unlock()
}

func (l *Log) notify() {
	l.mu.Lock()
	fn := l.onChange
	l.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (l *Log) Load() {
	l.mu.Lock()
	if l.loaded {
		l.mu.Unlock()
		return
	}
	l.loaded = true
	defer close(l.ready)
	if l.path == "" {
		l.mu.Unlock()
		return
	}
	path := l.path
	clears := l.clears
	var size int64
	if st, err := os.Stat(path); err == nil {
		size = st.Size()
	}
	l.mu.Unlock()
	if size == 0 {
		return
	}

	f, err := openJournal(path)
	if err != nil {
		return
	}
	loaded, total := loadJournal(io.LimitReader(f, size), journalMaxLen, logBodyBudget)
	_ = f.Close()

	l.mu.Lock()
	cleared := l.clears != clears
	if cleared {
		loaded, total = nil, 0
	}
	live := l.entries
	liveIDs := l.ids
	liveSaved := l.saved
	l.entries = make([]har.Entry, 0, len(loaded)+len(live))
	l.ids = make([]uint64, 0, len(loaded)+len(live))
	l.saved = make([]bool, 0, len(loaded)+len(live))
	for i := range loaded {
		l.entries = append(l.entries, loaded[i])
		l.ids = append(l.ids, l.nextID)
		l.saved = append(l.saved, true)
		l.nextID++
	}
	l.entries = append(l.entries, live...)
	l.ids = append(l.ids, liveIDs...)
	l.saved = append(l.saved, liveSaved...)
	l.reindexLocked()
	l.epoch++
	l.shift = 0
	clear(l.changed)
	l.bodySize = 0
	l.stripAt = 0
	for i := range l.entries {
		l.bodySize += entryBodySize(&l.entries[i])
	}
	l.enforceBudgetLocked()
	compact := total > len(loaded)
	if compact || cleared {
		l.rewriteLocked()
	}
	l.mu.Unlock()
	l.notify()
}

func (l *Log) reindexLocked() {
	clear(l.index)
	for i, id := range l.ids {
		l.index[id] = i
	}
}

func entryBodySize(e *har.Entry) int64 {
	n := int64(len(e.Response.Content.Text) + len(e.Request.PostData.Text))
	for i := range e.WebSocketMessages {
		n += int64(len(e.WebSocketMessages[i].Data))
	}
	return n
}

func (l *Log) enforceBudgetLocked() {
	for l.bodySize > logBodyBudget && l.stripAt < len(l.entries)-1 {
		if n := stripBodies(&l.entries[l.stripAt]); n > 0 {
			l.bodySize -= n
			l.changed[l.stripAt] = struct{}{}
		}
		l.stripAt++
	}
}

func stripBodies(e *har.Entry) int64 {
	n := entryBodySize(e)
	if n > 0 {
		e.Response.Content.Text = ""
		e.Response.Content.Encoding = ""
		e.Request.PostData.Text = ""
		e.WebSocketMessages = nil
	}
	return n
}

func readJournal(r io.Reader, maxLine int, each func(line []byte)) {
	br := bufio.NewReaderSize(r, 64<<10)
	var line []byte
	overlong := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !overlong {
			line = append(line, chunk...)
			if len(line) > maxLine {
				overlong, line = true, nil
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if !overlong {
			if rec := bytes.TrimSpace(line); len(rec) > 0 {
				each(rec)
			}
		}
		overlong = false
		if cap(line) > 1<<20 {
			line = nil
		}
		line = line[:0]
		if err != nil {
			return
		}
	}
}

func loadJournal(r io.Reader, maxLine int, budget int64) (loaded []har.Entry, total int) {
	var bodies int64
	strip := 0
	readJournal(r, maxLine, func(line []byte) {
		e, err := har.ParseEntry(line)
		if err != nil {
			return
		}
		total++
		loaded = append(loaded, e)
		bodies += entryBodySize(&e)
		if len(loaded) > MaxEntries+logTrimChunk {
			for i := 0; i < logTrimChunk; i++ {
				bodies -= entryBodySize(&loaded[i])
			}
			loaded = append(loaded[:0:0], loaded[logTrimChunk:]...)
			strip = max(strip-logTrimChunk, 0)
		}
		for bodies > budget && strip < len(loaded)-1 {
			bodies -= stripBodies(&loaded[strip])
			strip++
		}
	})
	if len(loaded) > MaxEntries {
		loaded = loaded[len(loaded)-MaxEntries:]
	}
	return loaded, total
}

func (l *Log) openFileLocked() *os.File {
	if l.path == "" {
		return nil
	}
	if l.file == nil {
		_ = os.MkdirAll(filepath.Dir(l.path), persist.PrivateDir)
		f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_RDWR, persist.PrivateFile)
		if err != nil {
			return nil
		}
		if st, err := f.Stat(); err == nil && st.Size() > 0 {
			var last [1]byte
			if _, err := f.ReadAt(last[:], st.Size()-1); err == nil && last[0] != '\n' {
				_, _ = f.Write([]byte{'\n'})
			}
		}
		l.file = f
	}
	return l.file
}

func (l *Log) rewriteLocked() {
	if l.path == "" {
		return
	}
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	var buf bytes.Buffer
	for i := range l.entries {
		if !l.saved[i] {
			continue
		}
		if line, err := har.MarshalEntry(&l.entries[i]); err == nil {
			buf.Write(line)
			buf.WriteByte('\n')
		}
	}
	_ = os.MkdirAll(filepath.Dir(l.path), persist.PrivateDir)
	_ = os.WriteFile(l.path, buf.Bytes(), persist.PrivateFile)
}

func (l *Log) Recording() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.paused
}

func (l *Log) SetRecording(on bool) {
	l.mu.Lock()
	l.paused = !on
	l.mu.Unlock()
}

func (l *Log) Add(e har.Entry) uint64 {
	l.mu.Lock()
	if l.paused {
		l.mu.Unlock()
		return 0
	}
	id := l.nextID
	l.nextID++
	l.entries = append(l.entries, e)
	l.ids = append(l.ids, id)
	l.saved = append(l.saved, false)
	l.index[id] = len(l.entries) - 1
	l.bodySize += entryBodySize(&e)
	if len(l.entries) > MaxEntries+logTrimChunk {
		l.trimLocked(len(l.entries) - MaxEntries)
	}
	l.enforceBudgetLocked()
	l.mu.Unlock()
	l.notify()
	return id
}

func (l *Log) trimLocked(n int) {
	if n <= 0 || n > len(l.entries) {
		return
	}
	for i := 0; i < n; i++ {
		l.bodySize -= entryBodySize(&l.entries[i])
	}
	l.entries = append(l.entries[:0:0], l.entries[n:]...)
	l.ids = append(l.ids[:0:0], l.ids[n:]...)
	l.saved = append(l.saved[:0:0], l.saved[n:]...)
	l.reindexLocked()
	l.epoch++
	l.shift += n
	clear(l.changed)
	if l.stripAt -= n; l.stripAt < 0 {
		l.stripAt = 0
	}
}

func (l *Log) Update(id uint64, fn func(e *har.Entry)) {
	if id == 0 || fn == nil {
		return
	}
	l.mu.Lock()
	i, ok := l.index[id]
	if !ok {
		l.mu.Unlock()
		return
	}
	e := &l.entries[i]
	before := entryBodySize(e)
	fn(e)
	l.bodySize += entryBodySize(e) - before
	l.changed[i] = struct{}{}
	l.enforceBudgetLocked()
	l.mu.Unlock()
	l.notify()
}

func (l *Log) Finish(id uint64) {
	if id == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	i, ok := l.index[id]
	if !ok || l.saved[i] {
		return
	}
	l.saveLocked(i)
}

func (l *Log) saveLocked(i int) {
	l.saved[i] = true
	f := l.openFileLocked()
	if f == nil {
		return
	}
	line, err := har.MarshalEntry(&l.entries[i])
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
}

func (l *Log) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		if !l.saved[i] {
			l.saveLocked(i)
		}
	}
}

func (l *Log) Close() {
	l.Flush()
	l.mu.Lock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	l.mu.Unlock()
}

func (l *Log) Clear() {
	l.mu.Lock()
	l.entries = nil
	l.ids = nil
	l.saved = nil
	clear(l.index)
	clear(l.changed)
	l.epoch++
	l.clears++
	l.shift = 0
	l.bodySize = 0
	l.stripAt = 0
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	if l.path != "" {
		_ = os.Remove(l.path)
	}
	l.mu.Unlock()
	l.notify()
}

func (l *Log) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

func (l *Log) Snapshot() *har.HAR {
	l.mu.Lock()
	defer l.mu.Unlock()
	return &har.HAR{
		Version: "1.2",
		Creator: har.Creator{Name: "Rete Explorer", Version: "1"},
		Pages:   pagesOf(l.entries),
		Entries: append([]har.Entry(nil), l.entries...),
	}
}

func pagesOf(entries []har.Entry) []har.Page {
	var pages []har.Page
	seen := make(map[string]bool)
	for i := range entries {
		e := &entries[i]
		if e.PageRef == "" || seen[e.PageRef] {
			continue
		}
		seen[e.PageRef] = true
		pages = append(pages, har.Page{ID: e.PageRef, Title: e.Request.URL, StartedDateTime: e.StartedDateTime})
	}
	return pages
}

type View struct {
	Doc *har.HAR

	epoch  uint64
	primed bool

	Reset    bool
	Shift    int
	Changed  []int
	Appended int
}

func (l *Log) Sync(v *View) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	v.Reset, v.Shift, v.Appended = false, 0, 0
	v.Changed = v.Changed[:0]
	if v.Doc == nil {
		v.Doc = &har.HAR{Version: "1.2", Creator: har.Creator{Name: "Rete Explorer", Version: "1"}}
	}
	if !v.primed || v.epoch != l.epoch {
		v.Reset = true
		v.Shift = -1
		if v.primed && l.shift > 0 {
			v.Shift = l.shift
		}
		v.primed = true
		v.epoch = l.epoch
		l.shift = 0
		clear(l.changed)
		v.Doc.Entries = append(v.Doc.Entries[:0], l.entries...)
		return true
	}
	have := len(v.Doc.Entries)
	if have > len(l.entries) {
		have = len(l.entries)
		v.Doc.Entries = v.Doc.Entries[:have]
	}
	for i := range l.changed {
		if i < have {
			v.Doc.Entries[i] = l.entries[i]
			v.Changed = append(v.Changed, i)
		}
	}
	clear(l.changed)
	if len(l.entries) > have {
		v.Appended = len(l.entries) - have
		v.Doc.Entries = append(v.Doc.Entries, l.entries[have:]...)
	}
	return len(v.Changed) > 0 || v.Appended > 0
}
