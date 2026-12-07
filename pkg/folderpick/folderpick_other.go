//go:build !windows && !linux

package folderpick

func PickFolderDialog(string) (string, bool) { return "", false }

func Supported() bool { return false }
