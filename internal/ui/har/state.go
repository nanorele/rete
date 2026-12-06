package har

import (
	"bytes"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	"rete/internal/har"
	"rete/internal/ui/binview"
	"rete/internal/ui/widgets"
	"rete/internal/ui/workspace"

	"github.com/nanorele/gio/gesture"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/widget"
)

var errEmptyPath = errors.New("no file path given")

const (
	TabRequests = 0
	TabFiles    = 1
	TabPages    = 2
	TabInfo     = 3
)

type preparedLoad struct {
	doc        *har.HAR
	resources  []har.Resource
	rows       []rowDisplay
	pageCounts map[string]int
}

func prepareLoad(data []byte) (*preparedLoad, error) {
	doc, err := har.Parse(data)
	if err != nil {
		return nil, err
	}
	return &preparedLoad{
		doc:        doc,
		resources:  sortedResources(doc),
		rows:       buildRowCache(doc.Entries),
		pageCounts: countPageRequests(doc),
	}, nil
}

func countPageRequests(doc *har.HAR) map[string]int {
	counts := make(map[string]int, len(doc.Pages))
	for i := range doc.Entries {
		counts[doc.Entries[i].PageRef]++
	}
	return counts
}

type rowSet struct {
	live, next map[int]*widget.Clickable
}

func (r *rowSet) at(i int) *widget.Clickable {
	if r.next == nil {
		r.next = make(map[int]*widget.Clickable)
	}
	if c := r.next[i]; c != nil {
		return c
	}
	c := r.live[i]
	if c == nil {
		c = &widget.Clickable{}
	}
	r.next[i] = c
	return c
}

func (r *rowSet) commit() {
	r.live, r.next = r.next, r.live
	clear(r.next)
}

func resetRowSlots(slots []*widget.Clickable, n int) []*widget.Clickable {
	if cap(slots) < n {
		return make([]*widget.Clickable, n)
	}
	slots = slots[:n]
	clear(slots)
	return slots
}

type loadResult struct {
	prepared  *preparedLoad
	data      []byte
	name      string
	err       error
	banner    string
	bannerErr bool
	isBanner  bool
}

type Section struct {
	host *Host

	BrowseBtn widget.Clickable
	ClearBtn  widget.Clickable

	Doc       *har.HAR
	Resources []har.Resource
	Source    string
	Banner    string
	BannerErr bool

	TopTab   int
	TabReq   widget.Clickable
	TabFiles widget.Clickable
	TabPages widget.Clickable
	TabInfo  widget.Clickable

	PagesList widget.List
	PageRows  []*widget.Clickable
	pageSet   rowSet
	SelPageID string
	pageCount map[string]int
	docGen    int
	liveBase  int
	bodyStale bool
	inspFor   string
	visIdx    []int
	visKey    string
	visValid  bool
	filter    string
	followEnd bool

	ReqList        widget.List
	ReqRows        []*widget.Clickable
	reqSet         rowSet
	Table          *widgets.Table
	tableMid       *widgets.Table
	tableSmall     *widgets.Table
	tableTiny      *widgets.Table
	SelReq         int
	SplitRatio     float32
	SplitDrag      gesture.Drag
	SplitDragX     float32
	splitPx        float32
	leftDrawn      int
	InspTab        int
	InspTabReq     widget.Clickable
	InspTabResp    widget.Clickable
	ReqHdrList     widget.List
	RespHdrList    widget.List
	HdrSplitDrag   gesture.Drag
	HdrDragY       float32
	hdrPx          float32
	hdrSliderY     int
	hdrDrawnH      int
	HdrH           float32
	RunBtn         widget.Clickable
	ReqCopyBtn     widget.Clickable
	Pretty         bool
	PrettyBtn      widget.Clickable
	ReqViewer      *workspace.ResponseViewer
	ReqViewerKey   string
	ReqScrollDrag  gesture.Drag
	ReqScrollDragY float32
	BodySearch     workspace.SearchBox
	BodyBin        binview.Picker

	FileList        widget.List
	FileRows        []*widget.Clickable
	fileSet         rowSet
	SelFile         int
	CopyBodyBtn     widget.Clickable
	FileViewer      *workspace.ResponseViewer
	FileViewerKey   string
	FileScrollDrag  gesture.Drag
	FileScrollDragY float32
	FileSearch      workspace.SearchBox
	FileBin         binview.Picker

	ExportDirBtn widget.Clickable
	ExportZipBtn widget.Clickable

	InfoList widget.List

	rowCache     []rowDisplay
	bodyCache    []byte
	bodyCacheKey string

	infoRows   []infoKV
	infoCached bool

	loaded     chan loadResult
	dialogOpen atomic.Bool
}

func (st *Section) inspectorBody(key string, build func() []byte) []byte {
	if st.bodyCacheKey != key {
		st.bodyCacheKey = key
		st.bodyCache = build()
		st.bodyStale = false
	} else if st.bodyStale {
		st.bodyStale = false
		if b := build(); !bytes.Equal(b, st.bodyCache) {
			st.bodyCache = b
			st.ReqViewerKey = ""
		}
	}
	return st.bodyCache
}

func (st *Section) Ensure() {
	if st.loaded == nil {
		st.loaded = make(chan loadResult, 4)
	}
	if st.ReqViewer == nil {
		st.ReqViewer = workspace.NewResponseViewer()
	}
	if st.FileViewer == nil {
		st.FileViewer = workspace.NewResponseViewer()
	}
	if st.Table == nil {
		st.Table = widgets.NewTable(tableColumns())
	}
	if st.SplitRatio <= 0 {
		st.SplitRatio = 0.42
	}
	if st.HdrH <= 0 {
		st.HdrH = 150
	}
	if st.SelReq == 0 && st.Doc == nil {
		st.SelReq = -1
	}
	if st.SelFile == 0 && len(st.Resources) == 0 {
		st.SelFile = -1
	}
	st.ReqList.Axis = layout.Vertical
	st.FileList.Axis = layout.Vertical
	st.InfoList.Axis = layout.Vertical
	st.PagesList.Axis = layout.Vertical
	st.ReqHdrList.Axis = layout.Vertical
	st.RespHdrList.Axis = layout.Vertical
}

func (st *Section) visibleIndices() []int {
	if st.Doc == nil {
		return nil
	}
	key := st.SelPageID
	if st.filter != "" {
		key += "\x00" + st.filter
	}
	if !st.visValid || st.visKey != key {
		st.visKey = key
		st.visValid = true
		st.visIdx = st.visIdx[:0]
		for i := range st.Doc.Entries {
			e := &st.Doc.Entries[i]
			if st.SelPageID != "" && e.PageRef != st.SelPageID {
				continue
			}
			if st.filter != "" && !entryMatches(e, st.filter) {
				continue
			}
			st.visIdx = append(st.visIdx, i)
		}
	}
	return st.visIdx
}

func (st *Section) pageRequestCount(id string) int {
	if st.Doc == nil {
		return 0
	}
	if st.pageCount == nil {
		st.pageCount = countPageRequests(st.Doc)
	}
	return st.pageCount[id]
}

func (st *Section) resetDocumentView() {
	st.docGen++
	st.liveBase = 0
	st.bodyStale = false
	st.inspFor = ""
	for _, l := range []*widget.List{&st.ReqList, &st.FileList, &st.PagesList, &st.InfoList, &st.ReqHdrList, &st.RespHdrList} {
		l.Position = layout.Position{}
	}
	if st.ReqViewer != nil {
		st.BodySearch.Close(st.ReqViewer)
	}
	if st.FileViewer != nil {
		st.FileSearch.Close(st.FileViewer)
	}
}

func (st *Section) docKey(kind string, idx int) string {
	return "g" + strconv.Itoa(st.docGen) + "/" + kind + "/" + strconv.Itoa(idx+st.liveBase)
}

func (st *Section) selectPage(id string) {
	if st.SelPageID != id {
		st.ReqList.Position = layout.Position{}
	}
	st.SelPageID = id
	st.visValid = false
	if vis := st.visibleIndices(); len(vis) > 0 {
		st.SelReq = vis[0]
	} else {
		st.SelReq = -1
	}
	st.ReqViewerKey = ""
	st.bodyCacheKey = ""
}

func (st *Section) DrainLoads() bool {
	changed := false
	for {
		select {
		case r := <-st.loaded:
			switch {
			case r.isBanner:
				st.Banner = r.banner
				st.BannerErr = r.bannerErr
			case r.prepared != nil:
				st.applyPrepared(r.prepared, r.name)
			default:
				st.ApplyLoad(r.data, r.name, r.err)
			}
			changed = true
		default:
			return changed
		}
	}
}

func (st *Section) ApplyLoad(data []byte, name string, err error) {
	if err != nil {
		st.Banner = "Import failed: " + err.Error()
		st.BannerErr = true
		return
	}
	prep, perr := prepareLoad(data)
	if perr != nil {
		st.Banner = "Not a valid HAR file: " + perr.Error()
		st.BannerErr = true
		return
	}
	st.applyPrepared(prep, name)
}

func (st *Section) applyPrepared(prep *preparedLoad, name string) {
	doc := prep.doc
	st.Doc = doc
	st.Resources = prep.resources
	st.Source = name
	st.SelReq = -1
	st.SelFile = -1
	if len(doc.Entries) > 0 {
		st.SelReq = 0
	}
	if len(st.Resources) > 0 {
		st.SelFile = 0
	}
	st.ReqRows = nil
	st.FileRows = nil
	st.PageRows = nil
	st.reqSet, st.fileSet, st.pageSet = rowSet{}, rowSet{}, rowSet{}
	st.resetDocumentView()
	st.pageCount = prep.pageCounts
	st.SelPageID = ""
	st.visValid = false
	st.ReqViewerKey = ""
	st.FileViewerKey = ""
	st.bodyCacheKey = ""
	st.bodyCache = nil
	st.rowCache = prep.rows
	st.infoRows = nil
	st.infoCached = false
	st.BannerErr = false
	label := name
	if label == "" {
		label = "archive"
	}
	st.Banner = "Loaded " + label + " — " + itoaN(len(doc.Entries)) + " requests, " + itoaN(len(st.Resources)) + " files"
}

func (st *Section) clear() {
	st.Doc = nil
	st.Resources = nil
	st.Source = ""
	st.SelReq = -1
	st.SelFile = -1
	st.ReqRows = nil
	st.FileRows = nil
	st.PageRows = nil
	st.reqSet, st.fileSet, st.pageSet = rowSet{}, rowSet{}, rowSet{}
	st.resetDocumentView()
	st.pageCount = nil
	st.SelPageID = ""
	st.visValid = false
	st.visIdx = nil
	st.ReqViewerKey = ""
	st.FileViewerKey = ""
	st.bodyCacheKey = ""
	st.bodyCache = nil
	st.rowCache = nil
	st.infoRows = nil
	st.infoCached = false
	st.Banner = ""
	st.BannerErr = false
}

func (st *Section) ensureLoaded() {
	if st.loaded == nil {
		st.loaded = make(chan loadResult, 4)
	}
}

func (st *Section) queueLoad(data []byte, name string, err error) {
	if st.loaded == nil {
		return
	}
	select {
	case st.loaded <- loadResult{data: data, name: name, err: err}:
	default:
	}
}

func (st *Section) queuePrepared(data []byte, name string, err error) {
	if st.loaded == nil {
		return
	}
	r := loadResult{name: name, err: err}
	if err == nil {
		prep, perr := prepareLoad(data)
		if perr != nil {
			r = loadResult{isBanner: true, bannerErr: true, banner: "Not a valid HAR file: " + perr.Error()}
		} else {
			r.prepared = prep
		}
	}
	select {
	case st.loaded <- r:
	default:
	}
}

func (st *Section) LoadPathAsync(path string, invalidate func()) {
	st.ensureLoaded()
	path = strings.TrimSpace(strings.Trim(path, "\""))
	if path == "" {
		st.queueLoad(nil, "", errEmptyPath)
		if invalidate != nil {
			invalidate()
		}
		return
	}
	go func() {
		data, err := os.ReadFile(path)
		st.queuePrepared(data, baseName(path), err)
		if invalidate != nil {
			invalidate()
		}
	}()
}

func (st *Section) setBanner(msg string, isErr bool) {
	if st.loaded == nil {
		return
	}
	select {
	case st.loaded <- loadResult{banner: msg, bannerErr: isErr, isBanner: true}:
	default:
	}
}

func sortedResources(doc *har.HAR) []har.Resource {
	res := doc.Resources(false)
	sort.SliceStable(res, func(i, j int) bool { return res[i].ZipPath < res[j].ZipPath })
	return res
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func itoaN(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
