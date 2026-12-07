//go:build linux

package osopen

import (
	"net/url"
	"path/filepath"

	"github.com/godbus/dbus/v5"
)

func revealNative(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	uri := (&url.URL{Scheme: "file", Path: abs}).String()
	obj := conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1")
	call := obj.Call("org.freedesktop.FileManager1.ShowItems", 0, []string{uri}, "")
	return call.Err == nil
}
