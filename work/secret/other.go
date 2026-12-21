//go:build !darwin && !linux && !windows

package secret

func system(string) Store { return nil }
