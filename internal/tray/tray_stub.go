//go:build !windows && !(darwin && cgo)

package tray

func run(Options) bool { return false }
