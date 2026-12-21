//go:build windows

package main

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"xchaos/internal/proto"
)

// The test program is linked with the same rsrc_windows_*.syso as xChaos.exe,
// so Windows must read the same version details from it. (That it started at
// all also shows Windows accepts the manifest.)
func TestExeVersionDetails(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var zero windows.Handle
	size, err := windows.GetFileVersionInfoSize(self, &zero)
	if err != nil {
		t.Fatalf("no version details: %v", err)
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(self, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"ProductName":      "xChaos",
		"ProductVersion":   proto.AppVersion,
		"FileVersion":      proto.AppVersion,
		"OriginalFilename": "xChaos.exe",
	} {
		var p *uint16
		var n uint32
		if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\StringFileInfo\040904b0\`+key, unsafe.Pointer(&p), &n); err != nil {
			t.Errorf("%s: %v", key, err)
			continue
		}
		if got := windows.UTF16PtrToString(p); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	var fixed *windows.VS_FIXEDFILEINFO
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&fixed), &n); err != nil {
		t.Fatal(err)
	}
	if fixed.Signature != 0xfeef04bd {
		t.Errorf("fixed version signature %#x", fixed.Signature)
	}
}
