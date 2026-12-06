package mitm

import "rete/pkg/osopen"

// RevealInExplorer shows a file in the system's file manager.
func RevealInExplorer(path string) error { return osopen.Reveal(path) }
