package ui

import (
	"errors"
	"os"

	"rete/internal/ui/mitm"
	"rete/pkg/elevate"

	"github.com/nanorele/gio/layout"
)

func (ui *AppUI) mitmHost() *mitm.Host {
	return &mitm.Host{
		Theme:   ui.Theme,
		Window:  ui.Window,
		Elevate: ui.elevateAndRelaunch,
	}
}

func (ui *AppUI) layoutMITMSection(gtx layout.Context) layout.Dimensions {
	return ui.MITM.Layout(gtx, ui.mitmHost())
}

func (ui *AppUI) layoutMITMSidebar(gtx layout.Context) layout.Dimensions {
	return ui.MITM.LayoutSidebar(gtx, ui.mitmHost())
}

var (
	canRelaunchElevated  = elevate.CanRelaunch
	relaunchElevated     = elevate.Relaunch
	stopExplorerBrowsers = func(ui *AppUI) { ui.Web.StopBrowsers() }
	exitProcess          = os.Exit
)

func (ui *AppUI) elevateAndRelaunch(banner *string, extraArg string) {
	if !canRelaunchElevated() {
		*banner = "Administrator privileges required (no UAC available on this platform)"
		return
	}
	ui.persistNow()
	stopExplorerBrowsers(ui)
	err := relaunchElevated(elevate.Args(os.Args[1:], extraArg))
	switch {
	case err == nil:
		ui.shutdownAndExit()
	case errors.Is(err, elevate.ErrDenied):
		*banner = "Elevation denied"
	default:
		*banner = "Restart as admin failed: " + err.Error()
	}
}

func (ui *AppUI) shutdownAndExit() {
	if ui.MITM.Proxy != nil && ui.MITM.Proxy.Running() {
		ui.MITM.Proxy.Stop()
	}
	if ui.rootCancel != nil {
		ui.rootCancel()
	}
	ui.persistForExit()
	ui.Web.Close()
	exitProcess(0)
}
