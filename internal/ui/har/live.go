package har

import (
	"strconv"
	"strings"

	"rete/internal/har"

	"github.com/nanorele/gio/layout"
)

// SyncLive binds the section to a document that the caller owns and keeps
// appending to, such as a request journal being recorded. It is called after
// every change to doc.Entries:
//
//   - reset tells that the entries were rebuilt. shift is then the number of
//     entries dropped from the front, or negative when old and new indices are
//     unrelated; the selection follows the shift or is cleared.
//   - changed lists the indices of existing entries whose content moved on.
//
// Entries past the previously seen length count as appended. Selection,
// scroll position and the inspector survive appends and unrelated updates.
func (st *Section) SyncLive(doc *har.HAR, reset bool, shift int, changed []int) {
	st.Ensure()
	if doc == nil {
		st.Doc = nil
		st.rowCache = nil
		st.SelReq = -1
		st.visValid = false
		return
	}
	if st.Doc != doc || reset {
		sel := st.SelReq
		rebind := st.Doc != doc
		st.Doc = doc
		st.rowCache = buildRowCache(doc.Entries)
		st.ReqRows = nil
		st.reqSet = rowSet{}
		st.visValid = false
		st.pageCount = nil
		st.SelReq = -1
		if !rebind && shift > 0 {
			if sel >= shift {
				st.SelReq = sel - shift
			}
			st.liveBase += shift
			st.bodyStale = true
			st.followEnd = !st.ReqList.Position.BeforeEnd
			if st.filter == "" && st.SelPageID == "" {
				st.ReqList.Position.First = max(st.ReqList.Position.First-shift, 0)
			}
			return
		}
		st.docGen++
		st.liveBase = 0
		st.inspFor = ""
		st.ReqViewerKey = ""
		st.bodyCacheKey = ""
		st.bodyCache = nil
		st.bodyStale = false
		st.ReqList.Position = layout.Position{}
		st.followEnd = true
		return
	}
	if len(st.rowCache) < len(doc.Entries) {
		// A list showing its last row keeps following the newest request.
		st.followEnd = !st.ReqList.Position.BeforeEnd
		st.visValid = false
	}
	for i := len(st.rowCache); i < len(doc.Entries); i++ {
		st.rowCache = append(st.rowCache, rowFor(i, &doc.Entries[i]))
	}
	if len(st.rowCache) > len(doc.Entries) {
		st.rowCache = st.rowCache[:len(doc.Entries)]
		st.visValid = false
	}
	for _, i := range changed {
		if i < 0 || i >= len(doc.Entries) {
			continue
		}
		st.rowCache[i] = rowFor(i, &doc.Entries[i])
		if st.filter != "" {
			st.visValid = false
		}
		if i == st.SelReq {
			st.ReqViewerKey = ""
			st.bodyCacheKey = ""
		}
	}
	if st.SelReq >= len(doc.Entries) {
		st.SelReq = -1
	}
}

// SetFilter narrows the request list to entries whose method, status or URL
// contains text, ignoring case. An empty text shows everything.
func (st *Section) SetFilter(text string) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == st.filter {
		return
	}
	st.filter = text
	st.visValid = false
	st.ReqList.Position = layout.Position{}
}

// Filter returns the active request filter.
func (st *Section) Filter() string { return st.filter }

// VisibleCount is the number of requests the list currently shows.
func (st *Section) VisibleCount() int { return len(st.visibleIndices()) }

func entryMatches(e *har.Entry, lowerNeedle string) bool {
	if containsFold(e.Request.URL, lowerNeedle) || containsFold(e.Request.Method, lowerNeedle) {
		return true
	}
	if e.Response.Status > 0 && strings.Contains(strconv.Itoa(e.Response.Status), lowerNeedle) {
		return true
	}
	return containsFold(e.Response.Content.MimeType, lowerNeedle)
}

// containsFold reports whether s contains lowerNeedle, which must already be
// lower case, without allocating for ASCII haystacks.
func containsFold(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if n > len(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return strings.Contains(strings.ToLower(s), lowerNeedle)
		}
	}
	first := lowerNeedle[0]
	for i := 0; i+n <= len(s); i++ {
		if lowerASCII(s[i]) != first {
			continue
		}
		j := 1
		for j < n && lowerASCII(s[i+j]) == lowerNeedle[j] {
			j++
		}
		if j == n {
			return true
		}
	}
	return false
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// LayoutLive draws the request table and the inspector of a live document,
// without the import toolbar of the HAR viewer. empty is shown while nothing
// has been recorded yet.
func (st *Section) LayoutLive(gtx layout.Context, host *Host, empty string) layout.Dimensions {
	st.host = host
	st.Ensure()
	for st.InspTabReq.Clicked(gtx) {
		st.InspTab = 0
	}
	for st.InspTabResp.Clicked(gtx) {
		st.InspTab = 1
	}
	for st.PrettyBtn.Clicked(gtx) {
		st.Pretty = !st.Pretty
	}
	for st.ReqCopyBtn.Clicked(gtx) {
		st.copySelectedReqBody(gtx)
	}
	for st.RunBtn.Clicked(gtx) {
		st.runSelected()
	}
	if st.Doc == nil || len(st.Doc.Entries) == 0 {
		return centered(host.Theme, gtx, empty)
	}
	return st.requestsView(gtx)
}

// HandleLiveSearchShortcut toggles the body search of the inspector for a
// live document.
func (st *Section) HandleLiveSearchShortcut(gtx layout.Context) {
	if st.Doc == nil || st.ReqViewer == nil {
		return
	}
	if st.SelReq >= 0 && st.SelReq < len(st.Doc.Entries) {
		st.BodySearch.Toggle(gtx, st.ReqViewer)
	}
}
