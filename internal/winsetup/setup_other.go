//go:build !windows

package winsetup

import "errors"

// Run installs xChaos on Windows; elsewhere there's nothing to do.
func Run(Options) (launchedInstalled bool) { return false }

// Installed is false off Windows: nothing is installed.
func Installed() bool { return false }

// Uninstall is only available on Windows.
func Uninstall(string, bool) error { return errors.New("only xChaos for Windows installs itself") }
