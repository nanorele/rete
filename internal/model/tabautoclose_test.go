package model

import (
	"strings"
	"testing"
	"time"
)

func TestTabAutoCloseOptions(t *testing.T) {
	if got := strings.Join(TabAutoCloseValues(), ","); got != "off,1d,3d,1w,2w,1m,3m" {
		t.Errorf("values = %s", got)
	}
	for _, v := range []string{"", "bogus", "14"} {
		if NormalizeTabAutoClose(v) != TabAutoCloseDefault {
			t.Errorf("%q must fall back to the default", v)
		}
	}
	if NormalizeTabAutoClose("off") != "off" || NormalizeTabAutoClose("1m") != "1m" {
		t.Error("known values are kept")
	}
	cases := map[string]time.Duration{"off": 0, "1d": 24 * time.Hour, "2w": 14 * 24 * time.Hour, "": 14 * 24 * time.Hour, "3m": 90 * 24 * time.Hour}
	for v, want := range cases {
		if got := (AppSettings{TabAutoClose: v}).TabAutoCloseAfter(); got != want {
			t.Errorf("%q -> %v, want %v", v, got, want)
		}
	}
}

func TestTabAutoCloseEasyJSONRoundTrip(t *testing.T) {
	in := DefaultSettings()
	in.TabAutoClose = "1w"
	in.TabAutoCloseUnsaved = true
	data, err := in.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"tab_auto_close":"1w"`) || !strings.Contains(string(data), `"tab_auto_close_unsaved":true`) {
		t.Fatalf("encoded = %s", data)
	}
	var out AppSettings
	if err := out.UnmarshalJSON(data); err != nil {
		t.Fatal(err)
	}
	if out.TabAutoClose != "1w" || !out.TabAutoCloseUnsaved {
		t.Errorf("decoded = %q %v", out.TabAutoClose, out.TabAutoCloseUnsaved)
	}
	var old AppSettings
	if err := old.UnmarshalJSON([]byte(`{"theme":"dark","tab_auto_close":null}`)); err != nil {
		t.Fatal(err)
	}
	if old.TabAutoClose != "" || old.TabAutoCloseAfter() != 14*24*time.Hour {
		t.Error("a file without the key gets the two-week default")
	}
}
