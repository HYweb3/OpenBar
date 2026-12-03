//go:build !windows

package main

// hideAppFiles does nothing: the macOS build is an app bundle, whose files
// updates keep inside it.
func hideAppFiles() {}
