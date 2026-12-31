//go:build !ios

package main

// watchIsland does nothing here: elsewhere the safe area is as wide as what
// covers each side.
func watchIsland(func(islandSide)) {}
