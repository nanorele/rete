package mitm

import (
	"image"
	"strings"
	"time"

	"rete/internal/ui/theme"
	"rete/internal/ui/widgets"

	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

const (
	statusTTL   = 6 * time.Second
	statusLeave = 150 * time.Millisecond
)

func statusIsError(msg string) bool {
	m := strings.ToLower(msg)
	for _, w := range [...]string{"failed", "denied", "required", "error", "invalid"} {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}

func (s *UIState) statusBar(gtx layout.Context) layout.Dimensions {
	for s.StatusClose.Clicked(gtx) {
		s.StatusBanner = ""
	}
	if s.StatusBanner != s.statusShown {
		s.statusLeaving = ""
		if s.StatusBanner == "" {
			s.statusLeaving = s.statusShown
			s.statusLeaveAt = gtx.Now
		}
		s.statusShown = s.StatusBanner
		s.statusAt = gtx.Now
	}
	if s.StatusBanner != "" && !statusIsError(s.StatusBanner) {
		if left := statusTTL - gtx.Now.Sub(s.statusAt); left > 0 {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
		} else {
			s.statusLeaving = s.StatusBanner
			s.statusLeaveAt = gtx.Now
			s.StatusBanner = ""
			s.statusShown = ""
		}
	}
	msg := s.StatusBanner
	gone := float32(0)
	if msg == "" {
		if s.statusLeaving == "" {
			return layout.Dimensions{}
		}
		gone = float32(gtx.Now.Sub(s.statusLeaveAt)) / float32(statusLeave)
		if gone >= 1 || gone < 0 {
			s.statusLeaving = ""
			return layout.Dimensions{}
		}
		msg = s.statusLeaving
		gtx.Execute(op.InvalidateCmd{})
	}
	macro := op.Record(gtx.Ops)
	dims := s.statusContent(gtx, msg)
	call := macro.Stop()
	if gone == 0 {
		call.Add(gtx.Ops)
		return dims
	}
	dims.Size.Y = int(float32(dims.Size.Y)*(1-gone) + 0.5)
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	alpha := paint.PushOpacity(gtx.Ops, 1-gone)
	call.Add(gtx.Ops)
	alpha.Pop()
	area.Pop()
	return dims
}

func (s *UIState) statusContent(gtx layout.Context, msg string) layout.Dimensions {
	isErr := statusIsError(msg)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(widgets.HLine),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return bgBar(gtx, theme.BgDark, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(s.host.Theme, unit.Sp(11), msg)
							lbl.Color = theme.FgMuted
							if isErr {
								lbl.Color = onBar(theme.Danger)
							}
							lbl.MaxLines = 1
							lbl.Truncator = "…"
							d := lbl.Layout(gtx)
							d.Size.X = gtx.Constraints.Max.X
							return d
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return iconBtn(gtx, s.host.Theme, &s.StatusClose, widgets.IconClose)
						}),
					)
				})
			})
		}),
	)
}

type caJobResult struct {
	banner string
	ca     *CA
	help   bool
}

func (s *UIState) startCAJob(busy string, job func() caJobResult) bool {
	if s.caBusy {
		s.caQueue = append(s.caQueue, caQueued{busy: busy, job: job})
		return false
	}
	if s.caDone == nil {
		s.caDone = make(chan caJobResult, 1)
	}
	s.caBusy = true
	s.CABanner = busy
	done := s.caDone
	notify := s.redraw.notify
	go func() {
		done <- job()
		notify()
	}()
	return true
}

func (s *UIState) drainCAJobs() {
	if !s.caBusy {
		return
	}
	select {
	case r := <-s.caDone:
		s.caBusy = false
		if r.ca != nil {
			s.Proxy.SetCA(r.ca)
		}
		s.CABanner = r.banner
		if r.help {
			s.HelpOpen = true
		}
		if len(s.caQueue) > 0 {
			next := s.caQueue[0]
			s.caQueue = s.caQueue[1:]
			s.startCAJob(next.busy, next.job)
		}
	default:
	}
}

type caQueued struct {
	busy string
	job  func() caJobResult
}

func generateCAJob(dir string) caJobResult {
	ca, err := GenerateCA()
	if err != nil {
		return caJobResult{banner: "Generate failed: " + err.Error()}
	}
	if err := ca.Save(dir); err != nil {
		return caJobResult{banner: "Save failed: " + err.Error()}
	}
	return caJobResult{banner: "CA generated • " + ca.Fingerprint(), ca: ca}
}

func installTrustJob(certPath, okBanner string) caJobResult {
	if err := installTrustFn(certPath); err != nil {
		return caJobResult{banner: "Install failed: " + err.Error()}
	}
	return caJobResult{banner: okBanner, help: true}
}

func removeTrustJob(ca *CA, okBanner string) caJobResult {
	if err := uninstallTrustFn(ca); err != nil {
		return caJobResult{banner: "Remove failed: " + err.Error()}
	}
	return caJobResult{banner: okBanner}
}

func fillWidth(gtx layout.Context, d layout.Dimensions) layout.Dimensions {
	if d.Size.X < gtx.Constraints.Max.X {
		d.Size = image.Pt(gtx.Constraints.Max.X, d.Size.Y)
	}
	return d
}
