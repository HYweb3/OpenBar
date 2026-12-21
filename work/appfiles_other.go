//go:build !windows

package main

// hideAppFiles does nothing: the macOS build is an app bundle, whose files
// updates keep inside it, and the Linux build lives in its own folder
// (~/.local/openbar.app or /opt/openbar).
func hideAppFiles() {}
