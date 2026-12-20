package har

import (
	"errors"
	"slices"
	"strings"

	"rete/pkg/har"

	"github.com/nanorele/gio/layout"
)

var (
	ErrNoDocument   = errors.New("no HAR file is loaded")
	ErrNoSuchPage   = errors.New("page not found")
	ErrEntryRange   = errors.New("entry index out of range")
	ErrFileRange    = errors.New("file index out of range")
	ErrUnknownView  = errors.New("unknown view")
	ErrNotAHARInput = errors.New("not a valid HAR file")
)

var TopTabNames = []string{"requests", "files", "pages", "info"}

func (st *Section) Clear() { st.clear() }

type Prepared struct{ load *preparedLoad }

func Prepare(data []byte) (*Prepared, error) {
	prep, err := prepareLoad(data)
	if err != nil {
		return nil, errors.Join(ErrNotAHARInput, err)
	}
	return &Prepared{prep}, nil
}

func (st *Section) LoadPrepared(p *Prepared, name string) {
	st.Ensure()
	st.applyPrepared(p.load, name)
}

func (st *Section) Load(data []byte, name string) error {
	prep, err := Prepare(data)
	if err != nil {
		return err
	}
	st.LoadPrepared(prep, name)
	return nil
}

func (st *Section) VisibleEntries() []int { return slices.Clone(st.visibleIndices()) }

func (st *Section) PageRequests(id string) int { return st.pageRequestCount(id) }

func (st *Section) SelectPage(id string) error {
	if st.Doc == nil {
		return ErrNoDocument
	}
	if id != "" && !slices.ContainsFunc(st.Doc.Pages, func(p har.Page) bool { return p.ID == id }) {
		return ErrNoSuchPage
	}
	st.selectPage(id)
	return nil
}

func (st *Section) SelectEntry(i int) error {
	if st.Doc == nil {
		return ErrNoDocument
	}
	if i < 0 || i >= len(st.Doc.Entries) {
		return ErrEntryRange
	}
	pos := slices.Index(st.visibleIndices(), i)
	if pos < 0 {
		st.filter = ""
		st.selectPage("")
		pos = slices.Index(st.visibleIndices(), i)
	}
	st.SelReq = i
	st.TopTab = TabRequests
	st.ReqViewerKey = ""
	st.bodyCacheKey = ""
	st.ReqList.Position = layout.Position{First: max(pos, 0)}
	return nil
}

func (st *Section) SelectFile(i int) error {
	if st.Doc == nil {
		return ErrNoDocument
	}
	if i < 0 || i >= len(st.Resources) {
		return ErrFileRange
	}
	st.SelFile = i
	st.TopTab = TabFiles
	st.FileViewerKey = ""
	st.FileList.Position = layout.Position{First: i}
	return nil
}

func (st *Section) SetView(name string) error {
	i := slices.Index(TopTabNames, name)
	if i < 0 {
		return ErrUnknownView
	}
	st.TopTab = i
	return nil
}

func (st *Section) ViewName() string {
	if st.TopTab < 0 || st.TopTab >= len(TopTabNames) {
		return TopTabNames[0]
	}
	return TopTabNames[st.TopTab]
}

func (st *Section) SetInspectResponse(resp bool) {
	st.InspTab = 0
	if resp {
		st.InspTab = 1
	}
}

func EntryMatches(e *har.Entry, text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	return text == "" || entryMatches(e, text)
}

func BaseName(p string) string { return baseName(p) }
