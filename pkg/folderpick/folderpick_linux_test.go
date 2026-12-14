//go:build linux

package folderpick

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestParsePortalResponse(t *testing.T) {
	picked := map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"file:///stub/My%20Dir/%D0%BF%D0%B0%D0%BF%D0%BA%D0%B0"})}
	cases := []struct {
		name    string
		body    []any
		want    string
		wantErr bool
	}{
		{"picked", []any{uint32(0), picked}, "/stub/My Dir/папка", false},
		{"cancelled", []any{uint32(1), map[string]dbus.Variant{}}, "", false},
		{"dismissed", []any{uint32(2), map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{})}}, "", false},
		{"no uris", []any{uint32(0), map[string]dbus.Variant{}}, "", false},
		{"short body", []any{uint32(0)}, "", true},
		{"wrong type", []any{"0", picked}, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parsePortalResponse(c.body)
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if got != c.want {
				t.Errorf("path = %q, want %q", got, c.want)
			}
		})
	}
}

func TestPathFromURI(t *testing.T) {
	if got := pathFromURI("https://example.com/x"); got != "" {
		t.Errorf("non-file URI accepted: %q", got)
	}
	if got := pathFromURI("file:///stub/u/a%23b"); got != "/stub/u/a#b" {
		t.Errorf("path = %q", got)
	}
}
