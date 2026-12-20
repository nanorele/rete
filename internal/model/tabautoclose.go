package model

import "time"

const TabAutoCloseDefault = "2w"

type TabAutoCloseOption struct {
	Value string
	Label string
	After time.Duration
}

const day = 24 * time.Hour

var TabAutoCloseOptions = []TabAutoCloseOption{
	{"off", "never", 0},
	{"1d", "1 day", day},
	{"3d", "3 days", 3 * day},
	{"1w", "1 week", 7 * day},
	{"2w", "2 weeks", 14 * day},
	{"1m", "1 month", 30 * day},
	{"3m", "3 months", 90 * day},
}

func TabAutoCloseValues() []string {
	out := make([]string, len(TabAutoCloseOptions))
	for i, o := range TabAutoCloseOptions {
		out[i] = o.Value
	}
	return out
}

func NormalizeTabAutoClose(v string) string {
	for _, o := range TabAutoCloseOptions {
		if o.Value == v {
			return v
		}
	}
	return TabAutoCloseDefault
}

func (s AppSettings) TabAutoCloseAfter() time.Duration {
	v := NormalizeTabAutoClose(s.TabAutoClose)
	for _, o := range TabAutoCloseOptions {
		if o.Value == v {
			return o.After
		}
	}
	return 0
}
