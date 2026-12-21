//go:build !windows && !(darwin && cgo)

package realtime

func keep() error { return nil }
