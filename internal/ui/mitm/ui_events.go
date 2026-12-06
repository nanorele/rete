package mitm

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rete/internal/ui/binview"

	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/widget"
)

// handleEvents processes all module-level widget events once per frame.
func (s *UIState) handleEvents(gtx layout.Context) {
	s.pollPointer(gtx)
	// Start / Stop.
	for s.StartBtn.Clicked(gtx) {
		switch {
		case s.Proxy.Running():
			s.Proxy.Stop()
			s.StatusBanner = "Proxy stopped"
		case !IsAdmin():
			s.host.Elevate(&s.StatusBanner, "--mitm-start")
		default:
			addr := strings.TrimSpace(s.BindAddr.Text())
			if err := s.Proxy.Start(addr); err != nil {
				s.StatusBanner = "Start failed: " + err.Error()
			} else {
				s.StatusBanner = "Proxy listening on " + s.Proxy.Addr()
				s.MarkDirty()
			}
		}
		s.host.Window.Invalidate() // refresh title-bar proxy status
	}

	// Clear with confirmation.
	for s.ClearBtn.Clicked(gtx) {
		if s.Store.Len() > 0 || s.Proxy.WS.Len() > 0 {
			s.ClearConfirmOpen = true
		}
	}
	for s.ClearYesBtn.Clicked(gtx) {
		s.clearAll()
	}
	for s.ClearNoBtn.Clicked(gtx) {
		s.ClearConfirmOpen = false
	}
	if s.ClearConfirmOpen {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				s.clearAll()
			}
		}
	}

	// View switcher.
	for s.SegHistory.Clicked(gtx) {
		s.View = ViewHistory
		s.MarkDirty()
	}
	for s.SegInterc.Clicked(gtx) {
		s.View = ViewIntercept
		s.MarkDirty()
	}
	for s.SegWS.Clicked(gtx) {
		s.View = ViewWebSockets
		s.MarkDirty()
	}
	for s.FilterClr.Clicked(gtx) {
		s.Filter.SetText("")
	}
	if s.menuView == "" {
		s.menuView = s.View
	}
	if s.menuView != s.View {
		s.menuView = s.View
		s.CtxOpen = false
		s.WSCtxOpen = false
	}

	// Inspector tabs / render modes / sections.
	for s.TabReq.Clicked(gtx) {
		s.ActTab = 0
	}
	for s.TabResp.Clicked(gtx) {
		s.ActTab = 1
	}
	for s.ViewRaw.Clicked(gtx) {
		s.RenderMode = 0
	}
	for s.ViewPretty.Clicked(gtx) {
		s.RenderMode = 1
	}
	for s.ViewHex.Clicked(gtx) {
		s.RenderMode = 2
	}
	for s.ViewRender.Clicked(gtx) {
		s.RenderMode = 3
	}
	s.BodyBin.Update(gtx)
	s.WSBin.Update(gtx)
	for s.SecHeaders.Clicked(gtx) {
		s.SecTab = 0
	}
	for s.SecBody.Clicked(gtx) {
		s.SecTab = 1
	}
	for s.SecParams.Clicked(gtx) {
		s.SecTab = 2
	}
	for s.SecCookies.Clicked(gtx) {
		s.SecTab = 3
	}
	for s.InspectorToggle.Clicked(gtx) {
		switch {
		case s.narrow && s.InspectorCollapsed:
			s.InspectorCollapsed = false
			s.narrowInspector = true
			s.MarkDirty()
		case s.narrow:
			s.narrowInspector = !s.narrowInspector
		default:
			s.InspectorCollapsed = !s.InspectorCollapsed
			s.MarkDirty()
		}
	}
	// Inspector action row (bus stubs) + copy.
	for s.InspCopy.Clicked(gtx) {
		if f := s.inspectedFlow(); f != nil {
			copyText(gtx, flowAsText(f, s.ActTab == 1))
			s.StatusBanner = "Copied to clipboard"
		}
	}

	// Manual interception.
	if s.InterceptSwitch.Update(gtx) {
		s.Proxy.Manual.SetOn(s.InterceptSwitch.Value)
		if s.InterceptSwitch.Value {
			s.View = ViewIntercept
		}
		s.MarkDirty()
	}
	if s.InterceptRespSw.Update(gtx) {
		s.Proxy.Manual.SetInterceptResponses(s.InterceptRespSw.Value)
		s.MarkDirty()
	}
	s.handleInterceptDecisions(gtx)
	s.viewRowEvents(gtx)

	// Row context menu + annotate.
	s.handleContextEvents(gtx)
}

func (s *UIState) clearAll() {
	s.Store.Clear()
	s.Proxy.WS.Clear()
	s.Selected = 0
	s.WSSelected = 0
	s.ClearConfirmOpen = false
}

func secondaryPress(gtx layout.Context, tag event.Tag) bool {
	hit := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press && pe.Buttons.Contain(pointer.ButtonSecondary) {
			hit = true
		}
	}
	return hit
}

// viewRowEvents polls the central-view list rows. Like the sidebar, these
// MUST be polled here (before the view's material.List renders) rather than
// inside the List element closures, which never receive the events.
func (s *UIState) viewRowEvents(gtx layout.Context) {
	switch s.View {
	case ViewHistory:
		for i := range histCols {
			for s.SortClicks[i].Clicked(gtx) {
				if s.SortColumn == histCols[i] {
					s.SortAsc = !s.SortAsc
				} else {
					s.SortColumn = histCols[i]
					s.SortAsc = true
				}
				s.MarkDirty()
			}
		}
		if s.HideNoiseSw.Update(gtx) {
			// filter refresh only
		}
		clear(s.wsRowLive)
		for id, w := range s.rowLive {
			for w.Click.Clicked(gtx) {
				s.Selected = id
			}
			for w.More.Clicked(gtx) {
				s.CtxOpen = true
				s.CtxFlowID = id
				s.CtxPos = s.LocalPtr
			}
			if secondaryPress(gtx, &w.ctx) {
				s.CtxOpen = true
				s.CtxFlowID = id
				s.CtxPos = s.LocalPtr
			}
		}
	case ViewWebSockets:
		clear(s.rowLive)
		for id, w := range s.wsRowLive {
			for w.Click.Clicked(gtx) {
				s.WSSelected = id
			}
			if secondaryPress(gtx, &w.ctx) {
				s.WSCtxOpen = true
				s.WSCtxID = id
				s.CtxPos = s.LocalPtr
			}
		}
	default:
		clear(s.rowLive)
		clear(s.wsRowLive)
	}
}

func (s *UIState) flowRowWidgets(id uint64) *rowWidgets {
	if s.rowNext == nil {
		s.rowNext = make(map[uint64]*rowWidgets)
	}
	if w := s.rowNext[id]; w != nil {
		return w
	}
	w := s.rowLive[id]
	if w == nil {
		w = &rowWidgets{}
	}
	s.rowNext[id] = w
	return w
}

func (s *UIState) wsRowWidget(id uint64) *rowWidgets {
	if s.wsRowNext == nil {
		s.wsRowNext = make(map[uint64]*rowWidgets)
	}
	if w := s.wsRowNext[id]; w != nil {
		return w
	}
	w := s.wsRowLive[id]
	if w == nil {
		w = &rowWidgets{}
	}
	s.wsRowNext[id] = w
	return w
}

func resetRowSlots(slots []*widget.Clickable, n int) []*widget.Clickable {
	if cap(slots) < n {
		return make([]*widget.Clickable, n)
	}
	slots = slots[:n]
	clear(slots)
	return slots
}

// sidebarEvents processes zone-B (accordion) widget events. It MUST run
// within the sidebar layout pass so the polled widgets are laid out in the same
// subtree; polling them from zone C (handleEvents) never receives events.
func (s *UIState) sidebarEvents(gtx layout.Context) {
	// Accordion section headers.
	for s.SecTargetsHdr.Clicked(gtx) {
		s.SecTargetsOpen = !s.SecTargetsOpen
		s.MarkDirty()
	}
	for s.SecTLSHdr.Clicked(gtx) {
		s.SecTLSOpen = !s.SecTLSOpen
		s.MarkDirty()
	}
	for s.SecIRulesHdr.Clicked(gtx) {
		s.SecIRulesOpen = !s.SecIRulesOpen
		s.MarkDirty()
	}
	for s.SecMRHdr.Clicked(gtx) {
		s.SecMROpen = !s.SecMROpen
		s.MarkDirty()
	}
	for s.SecScopeHdr.Clicked(gtx) {
		s.SecScopeOpen = !s.SecScopeOpen
		s.MarkDirty()
	}

	s.handleCAEvents(gtx)

	// Decrypt HTTPS toggle.
	if s.DecryptSwitch.Update(gtx) {
		if s.DecryptSwitch.Value {
			if s.Proxy.CA() == nil {
				s.DecryptSwitch.Value = false
				s.DecryptHint = "Generate a CA below first: HTTPS decryption needs a root certificate."
			} else {
				s.DecryptHint = ""
				s.Proxy.SetIntercept(true)
				s.MarkDirty()
			}
		} else {
			s.DecryptHint = ""
			s.Proxy.SetIntercept(false)
			s.MarkDirty()
		}
	}

	s.targetsEvents(gtx)
	s.iRulesEvents(gtx)
	s.mrEvents(gtx)
	s.scopeEvents(gtx)
}

func (s *UIState) targetsEvents(gtx layout.Context) {
	for s.TargetAddBtn.Clicked(gtx) {
		s.addTarget()
	}
	if editorSubmitted(gtx, &s.TargetInput) {
		s.addTarget()
	}
	for _, t := range s.Proxy.Targets.Snapshot() {
		row := s.TargetRows[t.Domain]
		if row == nil {
			continue
		}
		for row.Expand.Clicked(gtx) {
			row.Expanded = !row.Expanded
			if row.Expanded && row.AddrInput.Text() == "" {
				row.AddrInput.SetText(t.UpstreamAddr)
			}
		}
		for row.Remove.Clicked(gtx) {
			s.Proxy.Targets.Remove(t.Domain)
			delete(s.TargetRows, t.Domain)
			s.MarkDirty()
		}
		for row.Copy.Clicked(gtx) {
			copyText(gtx, HostsLine(t.Domain))
			s.StatusBanner = "Copied hosts line"
		}
		for row.UpstreamAuto.Clicked(gtx) {
			s.Proxy.Targets.Update(t.Domain, func(tg *Target) { tg.Upstream = UpstreamAuto })
			s.MarkDirty()
		}
		for row.UpstreamManual.Clicked(gtx) {
			s.Proxy.Targets.Update(t.Domain, func(tg *Target) { tg.Upstream = UpstreamManual })
			s.MarkDirty()
		}
		for row.TLSDecrypt.Clicked(gtx) {
			s.Proxy.Targets.Update(t.Domain, func(tg *Target) { tg.TLS = TLSDecrypt })
			s.MarkDirty()
		}
		for row.TLSTunnel.Clicked(gtx) {
			s.Proxy.Targets.Update(t.Domain, func(tg *Target) { tg.TLS = TLSTunnel })
			s.MarkDirty()
		}
		if row.DoH.Update(gtx) {
			doh := row.DoH.Value
			s.Proxy.Targets.Update(t.Domain, func(tg *Target) { tg.DoH = doh })
			s.MarkDirty()
		}
		if addr := strings.TrimSpace(row.AddrInput.Text()); row.Expanded && addr != t.UpstreamAddr {
			s.Proxy.Targets.Update(t.Domain, func(tg *Target) { tg.UpstreamAddr = addr })
			s.MarkDirty()
		}
		if row.Expanded && row.delaySeeded {
			ds := strings.TrimSpace(row.DelayInput.Text())
			ms, err := 0, error(nil)
			if ds != "" {
				ms, err = strconv.Atoi(ds)
			}
			if err == nil && ms >= 0 && time.Duration(ms)*time.Millisecond != t.Delay {
				s.Proxy.Targets.Update(t.Domain, func(tg *Target) { tg.Delay = time.Duration(ms) * time.Millisecond })
				s.MarkDirty()
			}
		}
	}
}

func (s *UIState) iRulesEvents(gtx layout.Context) {
	for s.IRulesReqTab.Clicked(gtx) {
		s.IRulesActive = HeldRequest
	}
	for s.IRulesRespTab.Clicked(gtx) {
		s.IRulesActive = HeldResponse
	}
	if s.IRuleEnableSw.Update(gtx) {
		s.Proxy.IRules.SetEnabled(s.IRulesActive, s.IRuleEnableSw.Value)
		s.MarkDirty()
	}
	for s.IRulePresetImg.Clicked(gtx) {
		_, have := s.Proxy.IRules.Snapshot(s.IRulesActive)
		for _, ext := range noiseExts {
			ext = strings.TrimPrefix(ext, ".")
			dup := false
			for _, c := range have {
				if c.Not && c.Field == CondFileType && strings.EqualFold(strings.TrimPrefix(c.Value, "."), ext) {
					dup = true
					break
				}
			}
			if !dup {
				s.Proxy.IRules.Add(s.IRulesActive, InterceptCond{Enabled: true, Not: true, Field: CondFileType, Value: ext})
			}
		}
		s.Proxy.IRules.SetEnabled(s.IRulesActive, true)
		s.MarkDirty()
	}
	for s.IRuleFieldBtn.Clicked(gtx) {
		s.IRuleFieldSel = (s.IRuleFieldSel + 1) % len(condFields)
	}
	for s.IRuleOrBtn.Clicked(gtx) {
		s.IRuleOr = !s.IRuleOr
	}
	for s.IRuleAddBtn.Clicked(gtx) {
		s.addIRule()
	}
	if editorSubmitted(gtx, &s.IRuleValInput) {
		s.addIRule()
	}
	_, conds := s.Proxy.IRules.Snapshot(s.IRulesActive)
	for i := range conds {
		if i >= len(s.IRuleRows) {
			break
		}
		r := s.IRuleRows[i]
		if r.Enable.Update(gtx) {
			en := r.Enable.Value
			s.Proxy.IRules.Update(s.IRulesActive, i, func(cc *InterceptCond) { cc.Enabled = en })
			s.MarkDirty()
		}
		for r.Remove.Clicked(gtx) {
			s.Proxy.IRules.Remove(s.IRulesActive, i)
			s.MarkDirty()
		}
	}
}

func (s *UIState) addIRule() {
	field := condFields[s.IRuleFieldSel]
	value := strings.TrimSpace(s.IRuleValInput.Text())
	if value == "" && field != CondScope {
		return
	}
	s.Proxy.IRules.Add(s.IRulesActive, InterceptCond{Enabled: true, Or: s.IRuleOr, Field: field, Value: value})
	s.IRuleValInput.SetText("")
	s.MarkDirty()
}

func editorSubmitted(gtx layout.Context, ed *widget.Editor) bool {
	submitted := false
	for {
		ev, ok := ed.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	return submitted
}

func (s *UIState) addMR() {
	pattern := strings.TrimSpace(s.MRPatInput.Text())
	if pattern == "" {
		return
	}
	s.Proxy.MR.Add(MatchReplaceRule{
		Enabled: true, Type: mrTypeVals[s.MRTypeSel], Area: mrAreaVals[s.MRAreaSel],
		Pattern: pattern, Replacement: s.MRReplInput.Text(),
		IsRegex: s.MRRegexSw.Value, Comment: s.MRCommInput.Text(),
	})
	s.MRPatInput.SetText("")
	s.MRReplInput.SetText("")
	s.MRCommInput.SetText("")
	s.MarkDirty()
}

func (s *UIState) addScope() {
	pattern := strings.TrimSpace(s.ScopePatInput.Text())
	if pattern == "" {
		return
	}
	s.Proxy.ScopeR.Add(ScopeRule{
		Enabled: true, Kind: scopeKinds[s.ScopeKindSel], Field: scopeFields[s.ScopeFieldSel],
		Pattern: pattern,
	})
	s.ScopePatInput.SetText("")
	s.MarkDirty()
}

func (s *UIState) mrEvents(gtx layout.Context) {
	for s.MRTypeBtn.Clicked(gtx) {
		s.MRTypeSel = (s.MRTypeSel + 1) % len(mrTypeVals)
	}
	for s.MRAreaBtn.Clicked(gtx) {
		s.MRAreaSel = (s.MRAreaSel + 1) % len(mrAreaVals)
	}
	s.MRRegexSw.Update(gtx)
	for s.MRAddBtn.Clicked(gtx) {
		s.addMR()
	}
	submitted := editorSubmitted(gtx, &s.MRPatInput)
	submitted = editorSubmitted(gtx, &s.MRReplInput) || submitted
	submitted = editorSubmitted(gtx, &s.MRCommInput) || submitted
	if submitted {
		s.addMR()
	}
	for s.MRPresetCSP.Clicked(gtx) {
		for _, h := range []string{"Content-Security-Policy", "X-Frame-Options"} {
			s.Proxy.MR.Add(MatchReplaceRule{Enabled: true, Type: MRResponse, Area: MRHeader, Pattern: h, Replacement: "", Comment: "strip security header"})
		}
		s.MarkDirty()
	}
	mrs := s.Proxy.MR.Snapshot()
	for i := range mrs {
		if i >= len(s.MRRows) {
			break
		}
		r := s.MRRows[i]
		if r.Enable.Update(gtx) {
			en := r.Enable.Value
			s.Proxy.MR.Update(i, func(mm *MatchReplaceRule) { mm.Enabled = en })
			s.MarkDirty()
		}
		for r.Remove.Clicked(gtx) {
			s.Proxy.MR.Remove(i)
			s.MarkDirty()
		}
		for r.Up.Clicked(gtx) {
			s.Proxy.MR.Move(i, -1)
			s.MarkDirty()
		}
		for r.Down.Clicked(gtx) {
			s.Proxy.MR.Move(i, 1)
			s.MarkDirty()
		}
	}
}

func (s *UIState) scopeEvents(gtx layout.Context) {
	for s.ScopeKindBtn.Clicked(gtx) {
		s.ScopeKindSel = (s.ScopeKindSel + 1) % len(scopeKinds)
	}
	for s.ScopeFieldBtn.Clicked(gtx) {
		s.ScopeFieldSel = (s.ScopeFieldSel + 1) % len(scopeFields)
	}
	for s.ScopeAddBtn.Clicked(gtx) {
		s.addScope()
	}
	if editorSubmitted(gtx, &s.ScopePatInput) {
		s.addScope()
	}
	scopes := s.Proxy.ScopeR.Snapshot()
	for i := range scopes {
		if i >= len(s.ScopeRows) {
			break
		}
		r := s.ScopeRows[i]
		if r.Enable.Update(gtx) {
			en := r.Enable.Value
			s.Proxy.ScopeR.Update(i, func(ss *ScopeRule) { ss.Enabled = en })
			s.MarkDirty()
		}
		for r.Remove.Clicked(gtx) {
			s.Proxy.ScopeR.Remove(i)
			s.MarkDirty()
		}
	}
}

func (s *UIState) handleCAEvents(gtx layout.Context) {
	s.drainCAJobs()
	for s.GenCABtn.Clicked(gtx) {
		if s.caBusy {
			continue
		}
		dir := MITMDir()
		s.startCAJob("Generating CA…", func() caJobResult { return generateCAJob(dir) })
	}
	for s.InstallCABtn.Clicked(gtx) {
		ca := s.Proxy.CA()
		switch {
		case s.caBusy:
		case ca == nil:
			s.CABanner = "Generate a CA first"
		case !isAdminFn():
			s.host.Elevate(&s.CABanner, "--mitm-install-ca")
		default:
			path := CACertPath(MITMDir())
			s.startCAJob("Installing CA…", func() caJobResult {
				return installTrustJob(path, "CA installed into Windows trust • Firefox needs manual import — see \"Import guide\"")
			})
		}
	}
	for s.RemoveCABtn.Clicked(gtx) {
		switch {
		case s.caBusy:
		case !s.caRemovable():
		case !isAdminFn():
			s.host.Elevate(&s.CABanner, "--mitm-remove-ca")
		default:
			s.startCAJob("Removing CA…", func() caJobResult { return removeTrustJob("CA removed from trust store") })
		}
	}
	for s.ExportPEMBtn.Clicked(gtx) {
		if !s.caBusy {
			s.exportCA(false)
		}
	}
	for s.ExportDERBtn.Clicked(gtx) {
		if !s.caBusy {
			s.exportCA(true)
		}
	}
	for s.HelpBtn.Clicked(gtx) {
		s.HelpOpen = !s.HelpOpen
	}
	for s.RevealBtn.Clicked(gtx) {
		if err := RevealInExplorer(CACertPath(MITMDir())); err != nil {
			s.CABanner = "Reveal failed: " + err.Error()
		}
	}
	for s.CopyPathBtn.Clicked(gtx) {
		copyText(gtx, CACertPath(MITMDir()))
		s.CABanner = "Path copied to clipboard"
	}
}

func (s *UIState) caRemovable() bool {
	return trustInstalledForFn(s.Proxy.CA()) || trustInstalledFn()
}

func (s *UIState) exportCA(der bool) {
	ca := s.Proxy.CA()
	if ca == nil {
		s.CABanner = "Generate a CA first"
		return
	}
	var path string
	var data []byte
	if der {
		path = filepath.Join(MITMDir(), "rete-ca.der")
		data = ca.Cert.Raw
	} else {
		path = filepath.Join(MITMDir(), "rete-ca.pem")
		data = ca.CertPEM
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		s.CABanner = "Export failed: " + err.Error()
		return
	}
	s.CABanner = "Exported " + strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), ".")) + " → " + path
	_ = RevealInExplorer(path)
}

// handleInterceptDecisions processes Forward/Drop on the head of the queue.
func (s *UIState) handleInterceptDecisions(gtx layout.Context) {
	q := s.Proxy.Manual.Queue()
	if len(q) == 0 {
		for s.ForwardBtn.Clicked(gtx) {
		}
		for s.DropBtn.Clicked(gtx) {
		}
		return
	}
	head := q[0]
	for s.ForwardBtn.Clicked(gtx) {
		if s.HeldEditorFor != head.ID {
			continue
		}
		s.Proxy.Manual.Forward(head.ID, heldEdited(s.HeldEditor.Text(), s.heldLoaded, s.heldTail))
		s.HeldEditorFor = 0
	}
	for s.DropBtn.Clicked(gtx) {
		if s.HeldEditorFor != head.ID {
			continue
		}
		s.Proxy.Manual.Drop(head.ID)
		s.HeldEditorFor = 0
	}
}

// handleContextEvents handles the history row context menu + annotate popup.
func (s *UIState) handleContextEvents(gtx layout.Context) {
	for s.CtxCopyURL.Clicked(gtx) {
		if f := s.Store.FindByID(s.CtxFlowID); f != nil {
			copyText(gtx, f.URL)
			s.StatusBanner = "URL copied"
		}
		s.CtxOpen = false
	}
	for s.CtxCopyCurl.Clicked(gtx) {
		if f := s.Store.FindByID(s.CtxFlowID); f != nil {
			copyText(gtx, asCurl(f))
			s.StatusBanner = "curl copied"
		}
		s.CtxOpen = false
	}
	for s.CtxCopyReq.Clicked(gtx) {
		if f := s.Store.FindByID(s.CtxFlowID); f != nil {
			copyText(gtx, flowAsText(f, false))
			s.StatusBanner = "Request copied"
		}
		s.CtxOpen = false
	}
	for s.CtxAddScope.Clicked(gtx) {
		if f := s.Store.FindByID(s.CtxFlowID); f != nil && f.Host != "" {
			s.Proxy.ScopeR.Add(ScopeRule{Enabled: true, Kind: ScopeInclude, Field: "host", Pattern: f.Host})
			s.StatusBanner = "Added " + f.Host + " to scope"
			s.MarkDirty()
		}
		s.CtxOpen = false
	}
	for s.CtxDelete.Clicked(gtx) {
		s.Store.Delete(s.CtxFlowID)
		if s.Selected == s.CtxFlowID {
			s.Selected = 0
		}
		s.CtxOpen = false
	}
	for s.CtxAnnotate.Clicked(gtx) {
		s.AnnotateOpen = true
		s.annotateFocus = true
		s.AnnotateFlowID = s.CtxFlowID
		if f := s.Store.FindByID(s.CtxFlowID); f != nil {
			s.AnnotateComment.SetText(f.Comment)
		}
		s.CtxOpen = false
	}
	colors := annotateColorKeys()
	for i := range s.AnnotateColors {
		for s.AnnotateColors[i].Clicked(gtx) {
			s.Store.SetAnnotation(s.AnnotateFlowID, colors[i], s.AnnotateComment.Text())
		}
	}
	save := false
	for s.AnnotateSave.Clicked(gtx) {
		save = true
	}
	if s.AnnotateOpen && editorSubmitted(gtx, &s.AnnotateComment) {
		save = true
	}
	if save {
		if f := s.Store.FindByID(s.AnnotateFlowID); f != nil {
			s.Store.SetAnnotation(s.AnnotateFlowID, f.Highlight, s.AnnotateComment.Text())
		}
		s.AnnotateOpen = false
	}
	for s.WSCtxCopyMsg.Clicked(gtx) {
		if m := s.Proxy.WS.FindByID(s.WSCtxID); m != nil {
			if wsPayloadBinary(m) {
				copyText(gtx, binview.Format(m.Payload, binview.ModeHexDump))
			} else {
				copyText(gtx, string(m.Payload))
			}
			s.StatusBanner = "Message copied"
		}
		s.WSCtxOpen = false
	}
	for s.WSCtxCopyURL.Clicked(gtx) {
		if m := s.Proxy.WS.FindByID(s.WSCtxID); m != nil {
			copyText(gtx, m.URL)
			s.StatusBanner = "URL copied"
		}
		s.WSCtxOpen = false
	}
}

// ---------------------------------------------------------------------------
// Config persistence (debounced)
// ---------------------------------------------------------------------------

func (s *UIState) flushConfig(gtx layout.Context) {
	if s.Dirty() {
		s.saveAt = time.Now()
		s.savePending = true
	}
	if !s.savePending {
		return
	}
	left := 500*time.Millisecond - time.Since(s.saveAt)
	if left < 0 {
		s.savePending = false
		cfg := s.SnapshotConfig()
		go func() { _ = SaveConfig(cfg) }()
		return
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left + 20*time.Millisecond)})
}
