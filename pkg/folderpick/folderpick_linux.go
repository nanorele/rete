//go:build linux

package folderpick

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	portalDest      = "org.freedesktop.portal.Desktop"
	portalPath      = "/org/freedesktop/portal/desktop"
	portalChooser   = "org.freedesktop.portal.FileChooser"
	portalRequest   = "org.freedesktop.portal.Request"
	portalResponded = portalRequest + ".Response"
)

var errUnavailable = errors.New("folderpick: no picker available")

func Supported() bool {
	if portalAvailable() {
		return true
	}
	_, _, ok := pickerCommand("")
	return ok
}

func PickFolderDialog(title string) (string, bool) {
	if title == "" {
		title = "Choose a folder"
	}
	if path, err := pickPortal(title); err == nil {
		return path, path != ""
	}
	if path, err := pickCommand(title); err == nil {
		return path, path != ""
	}
	return "", false
}

func portalAvailable() bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	var version uint32
	v, err := conn.Object(portalDest, portalPath).GetProperty(portalChooser + ".version")
	if err != nil {
		return false
	}
	if err := v.Store(&version); err != nil {
		return false
	}
	return version >= 3
}

func pickPortal(title string) (string, error) {
	if !portalAvailable() {
		return "", errUnavailable
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", errUnavailable
	}
	defer conn.Close()

	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", errUnavailable
	}
	token := "rete" + hex.EncodeToString(raw[:])
	sender := strings.ReplaceAll(strings.TrimPrefix(conn.Names()[0], ":"), ".", "_")
	expected := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + token)

	signals := make(chan *dbus.Signal, 4)
	conn.Signal(signals)
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(portalRequest), dbus.WithMatchMember("Response")); err != nil {
		return "", errUnavailable
	}

	options := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(token),
		"directory":    dbus.MakeVariant(true),
		"multiple":     dbus.MakeVariant(false),
		"modal":        dbus.MakeVariant(true),
	}
	var handle dbus.ObjectPath
	parent, release := parentWindow()
	defer release()
	call := conn.Object(portalDest, portalPath).Call(portalChooser+".OpenFile", 0, parent, title, options)
	if call.Err != nil {
		return "", errUnavailable
	}
	if err := call.Store(&handle); err != nil {
		return "", errUnavailable
	}

	for sig := range signals {
		if sig.Name != portalResponded || (sig.Path != handle && sig.Path != expected) {
			continue
		}
		return parsePortalResponse(sig.Body)
	}
	return "", errUnavailable
}

func parsePortalResponse(body []any) (string, error) {
	if len(body) < 2 {
		return "", errUnavailable
	}
	code, ok := body[0].(uint32)
	if !ok {
		return "", errUnavailable
	}
	if code != 0 {
		return "", nil
	}
	results, ok := body[1].(map[string]dbus.Variant)
	if !ok {
		return "", errUnavailable
	}
	uris, ok := results["uris"].Value().([]string)
	if !ok || len(uris) == 0 {
		return "", nil
	}
	return pathFromURI(uris[0]), nil
}

func pathFromURI(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	return u.Path
}

func pickerCommand(title string) (string, []string, bool) {
	if p, err := exec.LookPath("zenity"); err == nil {
		return p, []string{"--file-selection", "--directory", "--title=" + title}, true
	}
	if p, err := exec.LookPath("kdialog"); err == nil {
		home, _ := os.UserHomeDir()
		return p, []string{"--title", title, "--getexistingdirectory", home}, true
	}
	return "", nil, false
}

func pickCommand(title string) (string, error) {
	name, args, ok := pickerCommand(title)
	if !ok {
		return "", errUnavailable
	}
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "", nil
		}
		return "", errUnavailable
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}
