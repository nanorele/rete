//go:build !windows || !(amd64 || arm64)

package browser

import (
	"rete/internal/browser/embed"
	"rete/internal/browser/engine"
)

const tabStripMirrored = false

type tabStrip struct{}

func openTabStrip(engine.Kind) *tabStrip { return nil }

func (t *tabStrip) release() {}

func (t *tabStrip) read(*embed.View) ([]WindowTab, bool) { return nil, false }

func (t *tabStrip) pick(*embed.View, int) error { return errNoTabStrip }

func (t *tabStrip) close(*embed.View, int) error { return errNoTabStrip }

func (t *tabStrip) add(*embed.View) error { return errNoTabStrip }
