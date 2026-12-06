package browser

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"sync"

	"rete/internal/har"
)

const (
	// MaxLogEntries caps how many requests a journal keeps in memory and
	// reloads from disk.
	MaxLogEntries = 5000
	logTrimChunk  = 500
	// MaxBodyBytes caps the size of one recorded body.
	MaxBodyBytes = 2 << 20
	// logBodyBudget caps the bodies all entries of one journal hold in memory.
	logBodyBudget = 192 << 20
	journalMaxLen = 64 << 20
)

// NetLog is the request journal of one profile. Browser sessions append to it
// from their protocol goroutines; the UI pulls changes with Sync. The journal
// survives page reloads, browser restarts and app restarts: it is emptied only
// by Clear.
type NetLog struct {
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
	onChange func()
}

// NewNetLog creates a journal persisted at path. An empty path keeps the
// journal in memory only.
func NewNetLog(path string) *NetLog {
	return &NetLog{path: path, index: make(map[uint64]int), changed: make(map[int]struct{}), nextID: 1}
}

// OnChange registers the callback fired after every mutation. It is called
// without the journal lock held and must not block.
func (l *NetLog) OnChange(fn func()) {
	l.mu.Lock()
	l.onChange = fn
	l.mu.Unlock()
}

func (l *NetLog) notify() {
	l.mu.Lock()
	fn := l.onChange
	l.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Load reads the journal file. Entries recorded before Load returns are kept
// after the loaded ones.
func (l *NetLog) Load() {
	l.mu.Lock()
	if l.loaded || l.path == "" {
		l.loaded = true
		l.mu.Unlock()
		return
	}
	l.loaded = true
	path := l.path
	l.mu.Unlock()

	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var loaded []har.Entry
	total := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), journalMaxLen)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		e, err := har.ParseEntry(line)
		if err != nil {
			continue
		}
		total++
		loaded = append(loaded, e)
		if len(loaded) > MaxLogEntries+logTrimChunk {
			loaded = append(loaded[:0:0], loaded[logTrimChunk:]...)
		}
	}
	if len(loaded) > MaxLogEntries {
		loaded = loaded[len(loaded)-MaxLogEntries:]
	}

	l.mu.Lock()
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
	if compact {
		l.rewriteLocked()
	}
	l.mu.Unlock()
	l.notify()
}

func (l *NetLog) reindexLocked() {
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

// enforceBudgetLocked drops the bodies of the oldest entries once the journal
// holds more body bytes than its budget.
func (l *NetLog) enforceBudgetLocked() {
	for l.bodySize > logBodyBudget && l.stripAt < len(l.entries)-1 {
		e := &l.entries[l.stripAt]
		if n := entryBodySize(e); n > 0 {
			e.Response.Content.Text = ""
			e.Response.Content.Encoding = ""
			e.Request.PostData.Text = ""
			e.WebSocketMessages = nil
			l.bodySize -= n
			l.changed[l.stripAt] = struct{}{}
		}
		l.stripAt++
	}
}

func (l *NetLog) openFileLocked() *os.File {
	if l.path == "" {
		return nil
	}
	if l.file == nil {
		_ = os.MkdirAll(filepath.Dir(l.path), 0o755)
		f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return nil
		}
		l.file = f
	}
	return l.file
}

func (l *NetLog) rewriteLocked() {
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
	_ = os.MkdirAll(filepath.Dir(l.path), 0o755)
	_ = os.WriteFile(l.path, buf.Bytes(), 0o644)
}

// Recording reports whether new requests are being journaled.
func (l *NetLog) Recording() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.paused
}

// SetRecording pauses or resumes journaling of new requests.
func (l *NetLog) SetRecording(on bool) {
	l.mu.Lock()
	l.paused = !on
	l.mu.Unlock()
}

// Add appends a request and returns its handle, or 0 when recording is
// paused.
func (l *NetLog) Add(e har.Entry) uint64 {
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
	if len(l.entries) > MaxLogEntries+logTrimChunk {
		l.trimLocked(len(l.entries) - MaxLogEntries)
	}
	l.enforceBudgetLocked()
	l.mu.Unlock()
	l.notify()
	return id
}

func (l *NetLog) trimLocked(n int) {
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

// Update mutates the entry behind a handle. It is a no-op once the entry has
// been trimmed or cleared.
func (l *NetLog) Update(id uint64, fn func(e *har.Entry)) {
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

// Finish marks an entry complete and writes it to the journal file. Calling
// it again is a no-op.
func (l *NetLog) Finish(id uint64) {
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

func (l *NetLog) saveLocked(i int) {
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

// Flush writes every entry that has not been finished yet, so requests still
// in flight when a browser stops are not lost.
func (l *NetLog) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		if !l.saved[i] {
			l.saveLocked(i)
		}
	}
}

// Close flushes the journal and releases its file.
func (l *NetLog) Close() {
	l.Flush()
	l.mu.Lock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	l.mu.Unlock()
}

// Clear empties the journal in memory and on disk.
func (l *NetLog) Clear() {
	l.mu.Lock()
	l.entries = nil
	l.ids = nil
	l.saved = nil
	clear(l.index)
	clear(l.changed)
	l.epoch++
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

// Len is the number of journaled requests.
func (l *NetLog) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

// Snapshot copies the journal into a standalone HAR document.
func (l *NetLog) Snapshot() *har.HAR {
	l.mu.Lock()
	defer l.mu.Unlock()
	return &har.HAR{
		Version: "1.2",
		Creator: har.Creator{Name: "Rete Explorer", Version: "1"},
		Entries: append([]har.Entry(nil), l.entries...),
	}
}

// LogView is the UI-side mirror of a journal. Sync brings it up to date and
// describes what moved, so a list bound to Doc.Entries can keep its place.
type LogView struct {
	Doc *har.HAR

	epoch  uint64
	primed bool

	// Reset is set when the document was rebuilt: entry indices are not
	// comparable with the previous ones except through Shift.
	Reset bool
	// Shift is how many entries were dropped from the front since the last
	// Sync. It is -1 when the journal was cleared or reloaded.
	Shift int
	// Changed lists the indices of entries that existed before this Sync and
	// were updated by it.
	Changed []int
	// Appended is how many entries this Sync added at the end.
	Appended int
}

// Sync copies pending journal changes into v and reports whether anything
// changed. A journal has a single mirror: Sync consumes the change set.
func (l *NetLog) Sync(v *LogView) bool {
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
