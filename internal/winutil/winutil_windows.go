//go:build windows

// Package winutil runs Windows' own tools (PowerShell) without flashing a
// console window, always from their absolute path in System32.
package winutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// System32 returns the Windows system folder.
func System32() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32")
}

// Hide stops cmd from opening a console window.
func Hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

// PowerShell runs a script with extra environment variables (pass paths
// this way, never by pasting them into the script) and returns its output.
func PowerShell(ctx context.Context, script string, env ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ps := filepath.Join(System32(), "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(), env...)
	Hide(cmd)
	return cmd.Output()
}
