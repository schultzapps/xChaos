//go:build !darwin && !windows

package capture

import "xchaos/internal/frame"

// LibVersion describes the capture backend.
func LibVersion() string { return "none" }

// Open is not supported here; this platform can only run the server.
func Open(id string, pcMAC frame.MAC) (Device, error) { return nil, ErrUnsupported }

// List returns adapters (informational only on this platform).
func List() ([]Iface, error) {
	l := baseList()
	sortIfaces(l)
	return l, nil
}

// PermissionHelp explains how to grant capture access.
func PermissionHelp() string { return "Packet capture is only supported on macOS and Windows." }

// CanFixPermissions reports whether FixPermissions is available.
func CanFixPermissions() bool { return false }

// FixPermissions is not available here.
func FixPermissions() error { return ErrUnsupported }
