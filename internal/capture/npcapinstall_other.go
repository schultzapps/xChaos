//go:build !windows

package capture

import (
	"context"
	"errors"
)

// CanInstallNpcap reports whether InstallNpcap is available (Windows only).
func CanInstallNpcap() bool { return false }

// NpcapInstalled is always true off Windows: Npcap isn't needed there.
func NpcapInstalled() bool { return true }

// InstallNpcap is only available on Windows.
func InstallNpcap(context.Context, func(string)) error {
	return errors.New("Npcap is only needed on Windows")
}
