package main

import (
	"log"
	"os"
	"path/filepath"
	"slices"

	"rete/internal/persist"
	"rete/internal/ui"
	"rete/pkg/debuglog"

	"github.com/nanorele/gio/app"
)

const appTitle = "Rete Beta"
const bugReportURL = "https://github.com/nanorele/rete/issues/new"
const debugFlag = "--debug"

func main() {
	log.SetFlags(0)
	log.SetOutput(debuglog.Writer())
	applyDebugFlag(os.Args[1:], persist.ConfigDir)
	if err := persist.ConfigDirErr(); err != nil {
		debuglog.Print("config dir fallback ", persist.ConfigDir(), ": ", err.Error())
	}
	go func() {
		uiApp := ui.NewAppUI()
		uiApp.Title = appTitle
		uiApp.BugReportURL = bugReportURL
		applyStartupArgs(uiApp, os.Args[1:])
		if err := uiApp.Run(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func applyDebugFlag(args []string, dir func() string) bool {
	if !slices.Contains(args, debugFlag) {
		return false
	}
	debuglog.Enable(filepath.Join(dir(), debuglog.FileName))
	return true
}

func applyStartupArgs(u *ui.AppUI, args []string) {
	for _, a := range args {
		switch a {
		case "--mitm-start":
			u.SetSidebarSection("mitm")
			u.MITM.AutoStart = true
		case "--mitm-install-ca":
			u.SetSidebarSection("mitm")
			u.MITM.AutoInstallCA = true
		case "--mitm-remove-ca":
			u.SetSidebarSection("mitm")
			u.MITM.AutoRemoveCA = true
		}
	}
}
