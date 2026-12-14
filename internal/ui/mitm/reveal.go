package mitm

import "rete/pkg/osopen"

func RevealInExplorer(path string) error { return osopen.Reveal(path) }
