//go:build ignore

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"

	"github.com/andybalholm/brotli"
)

func main() {
	dir := filepath.Join("internal", "ui", "assets", "fonts", "ttf")
	entries, err := os.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	var rawTotal, brTotal int
	for _, e := range entries {
		name := e.Name()
		switch filepath.Ext(name) {
		case ".ttf", ".otf":
		default:
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			panic(err)
		}
		var buf bytes.Buffer
		w := brotli.NewWriterOptions(&buf, brotli.WriterOptions{Quality: 11, LGWin: 24})
		if _, err := w.Write(raw); err != nil {
			panic(err)
		}
		if err := w.Close(); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".br"), buf.Bytes(), 0o644); err != nil {
			panic(err)
		}
		rawTotal += len(raw)
		brTotal += buf.Len()
		report(name, len(raw), buf.Len())
	}
	report("TOTAL", rawTotal, brTotal)
}

func report(name string, raw, packed int) {
	ratio := strconv.FormatFloat(100*float64(packed)/float64(raw), 'f', 1, 64)
	line := padRight(name, 32) + " " + padLeft(strconv.Itoa(raw), 8) + " -> " + padLeft(strconv.Itoa(packed), 8) + "  (" + ratio + "%)\n"
	_, _ = os.Stdout.WriteString(line)
}

func padRight(s string, n int) string {
	for len(s) < n {
		s += " "
	}
	return s
}

func padLeft(s string, n int) string {
	for len(s) < n {
		s = " " + s
	}
	return s
}
