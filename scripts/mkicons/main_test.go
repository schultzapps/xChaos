package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"xchaos/internal/proto"
)

// The committed icons must match what mkicons draws. Pixels are compared,
// not bytes: Go versions compress PNG files differently.
func TestCommittedIconsAreCurrent(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, c := range []struct {
		path string
		want image.Image
	}{
		{"internal/tray/icons/menubar.png", template(32, false)},
		{"internal/tray/icons/menubar-off.png", template(32, true)},
		{"scripts/icons/app.png", appIcon(256, green, 0)},
	} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.path)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if !samePixels(got, c.want) {
			t.Errorf("%s is out of date: run go run ./scripts/mkicons", c.path)
		}
	}
	// The .ico files hold only bitmaps (no PNG), so they must match exactly.
	for _, c := range []struct {
		path string
		want []byte
	}{
		{"internal/tray/icons/on.ico", ico([]int{16, 20, 24, 32, 40, 48, 64}, func(n int) image.Image { return appIcon(n, green, 0) })},
		{"internal/tray/icons/off.ico", ico([]int{16, 20, 24, 32, 40, 48, 64}, func(n int) image.Image { return appIcon(n, grey, 0) })},
	} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.path)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, c.want) {
			t.Errorf("%s is out of date: run go run ./scripts/mkicons", c.path)
		}
	}
}

// The .exe version details come from AppVersion, so the .syso files must be
// made again whenever it changes.
func TestSysoMatchesAppVersion(t *testing.T) {
	for _, arch := range []string{"amd64", "386", "arm64"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "rsrc_windows_"+arch+".syso"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, versionInfo(proto.AppVersion)) {
			t.Errorf("rsrc_windows_%s.syso doesn't have version %s: run go run ./scripts/mkicons", arch, proto.AppVersion)
		}
		if !bytes.Contains(b, []byte(manifest)) {
			t.Errorf("rsrc_windows_%s.syso has an old manifest: run go run ./scripts/mkicons", arch)
		}
	}
}

func samePixels(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			r1, g1, b1, a1 := a.At(x, y).RGBA()
			r2, g2, b2, a2 := b.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				return false
			}
		}
	}
	return true
}
