// Command mkicons draws the xChaos icon and writes every size the apps need:
//
//	internal/tray/icons/   tray and menu-bar icons (embedded in the app)
//	scripts/icons/         app.icns (Mac app bundle), app.png, app.ico
//	rsrc_windows_*.syso    the icon of the Windows .exe files (Go links
//	                       these into Windows builds automatically)
//
// Run from the repository root:  go run ./scripts/mkicons
//
// The artwork is the same as internal/web/static/icon.svg: a dark rounded
// square with a green X and a ring in the middle. It is drawn from shapes so
// that no image editor or extra tool is needed.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

var (
	bg    = color.NRGBA{0x0e, 0x15, 0x12, 0xff}
	green = color.NRGBA{0x3d, 0xdc, 0x84, 0xff}
	grey  = color.NRGBA{0x8a, 0x94, 0x90, 0xff}
	black = color.NRGBA{0, 0, 0, 0xff}
)

func main() {
	must(os.MkdirAll("internal/tray/icons", 0o755))
	must(os.MkdirAll("scripts/icons", 0o755))

	// Windows notification area: full-colour icon, green when connected,
	// grey when stopped. Windows picks the size that suits the screen scale.
	trayIco := []int{16, 20, 24, 32, 40, 48, 64}
	write("internal/tray/icons/on.ico", ico(trayIco, func(n int) image.Image { return appIcon(n, green, 0) }))
	write("internal/tray/icons/off.ico", ico(trayIco, func(n int) image.Image { return appIcon(n, grey, 0) }))

	// macOS menu bar: a black "template" image that macOS recolours for light
	// and dark menu bars. 16 points, drawn at 2x for Retina screens.
	write("internal/tray/icons/menubar.png", pngBytes(template(32, false)))
	write("internal/tray/icons/menubar-off.png", pngBytes(template(32, true)))

	// Mac app bundle icon. macOS app icons sit on a transparent canvas with a
	// margin (about 10% each side), so the icon matches others in the Dock and Finder.
	icns := []struct {
		typ string
		n   int
	}{{"icp4", 16}, {"icp5", 32}, {"icp6", 64}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024},
		{"ic11", 32}, {"ic12", 64}, {"ic13", 256}, {"ic14", 512}}
	var body bytes.Buffer
	for _, e := range icns {
		p := pngBytes(appIcon(e.n, green, 0.1))
		body.WriteString(e.typ)
		binary.Write(&body, binary.BigEndian, uint32(8+len(p)))
		body.Write(p)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	write("scripts/icons/app.icns", out.Bytes())

	// Windows exe icon (embedded by scripts/build.sh), and a large PNG.
	write("scripts/icons/app.png", pngBytes(appIcon(256, green, 0)))
	exe := []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}
	draw := func(n int) image.Image { return appIcon(n, green, 0) }
	write("scripts/icons/app.ico", ico(exe, draw))
	for _, arch := range []string{"amd64", "386", "arm64"} {
		write("rsrc_windows_"+arch+".syso", syso(arch, exe, draw))
	}
}

// appIcon draws the full-colour icon on an n×n canvas, with the given
// margin (fraction of n) left transparent around the rounded square.
func appIcon(n int, fg color.NRGBA, margin float64) image.Image {
	return render(n, func(x, y float64) (color.NRGBA, float64) {
		// Work in the 64-unit space of icon.svg.
		m := margin * 64
		s := 64 / (64 - 2*m)
		u, v := (x*64-m)*s, (y*64-m)*s
		if !inRoundRect(u, v, 0, 0, 64, 64, 14) {
			return color.NRGBA{}, 0
		}
		// Thicker strokes at small sizes so the X stays readable.
		w := 7.0
		if n <= 24 {
			w = 9
		}
		if d := math.Hypot(u-32, v-32); d <= 6+1.5 {
			if d >= 6-1.5 {
				return fg, 1 // ring
			}
			return bg, 1 // hole in the middle of the ring
		}
		if segDist(u, v, 14, 16, 50, 48) <= w/2 || segDist(u, v, 50, 16, 14, 48) <= w/2 {
			return fg, 1
		}
		return bg, 1
	})
}

// template draws the menu-bar version: just the X and ring, in black on
// transparent. "off" draws it hollow so a stopped client looks different.
func template(n int, off bool) image.Image {
	return render(n, func(x, y float64) (color.NRGBA, float64) {
		u, v := x*64, y*64
		d := math.Hypot(u-32, v-32)
		const w = 9.0
		if d <= 9 {
			if d >= 5 {
				return black, 1 // ring
			}
			return color.NRGBA{}, 0 // see-through middle
		}
		if d <= 12 {
			return color.NRGBA{}, 0 // gap between the ring and the X
		}
		in := segDist(u, v, 8, 10, 56, 54) <= w/2 || segDist(u, v, 56, 10, 8, 54) <= w/2
		if !in {
			return color.NRGBA{}, 0
		}
		if off && (segDist(u, v, 8, 10, 56, 54) <= w/2-2.6 || segDist(u, v, 56, 10, 8, 54) <= w/2-2.6) {
			return color.NRGBA{}, 0 // outline only
		}
		return black, 1
	})
}

// render samples shape(x, y) (x, y in 0..1) 8×8 times per pixel for smooth edges.
func render(n int, shape func(x, y float64) (color.NRGBA, float64)) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	const ss = 8
	for py := 0; py < n; py++ {
		for px := 0; px < n; px++ {
			var r, g, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/ss) / float64(n)
					y := (float64(py) + (float64(sy)+0.5)/ss) / float64(n)
					c, cov := shape(x, y)
					if cov == 0 {
						continue
					}
					r += float64(c.R) * cov
					g += float64(c.G) * cov
					b += float64(c.B) * cov
					a += cov
				}
			}
			if a == 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{uint8(r/a + .5), uint8(g/a + .5), uint8(b/a + .5), uint8(a/(ss*ss)*255 + .5)})
		}
	}
	return img
}

func inRoundRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || y < y0 || x > x1 || y > y1 {
		return false
	}
	cx := math.Max(x0+r, math.Min(x, x1-r))
	cy := math.Max(y0+r, math.Min(y, y1-r))
	return math.Hypot(x-cx, y-cy) <= r
}

// segDist is the distance from (x, y) to the segment (ax, ay)-(bx, by).
func segDist(x, y, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := ((x-ax)*dx + (y-ay)*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(x-(ax+t*dx), y-(ay+t*dy))
}

// ico packs images into a Windows .ico file. The 256-pixel image is stored as
// PNG; smaller ones as classic bitmaps, which every Windows version reads.
func ico(sizes []int, draw func(int) image.Image) []byte {
	var hdr, data bytes.Buffer
	binary.Write(&hdr, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	off := 6 + 16*len(sizes)
	for _, n := range sizes {
		p := iconImage(n, draw)
		dim := uint8(n)
		if n >= 256 {
			dim = 0 // 0 means 256
		}
		hdr.Write([]byte{dim, dim, 0, 0})
		binary.Write(&hdr, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&hdr, binary.LittleEndian, [2]uint32{uint32(len(p)), uint32(off)})
		off += len(p)
		data.Write(p)
	}
	return append(hdr.Bytes(), data.Bytes()...)
}

// iconImage is one size of an icon, as stored in .ico files and in .exe resources.
func iconImage(n int, draw func(int) image.Image) []byte {
	if n >= 256 {
		return pngBytes(draw(n))
	}
	return dib(draw(n).(*image.NRGBA))
}

// syso writes a COFF object holding the icon as a Windows resource
// (RT_ICON images plus an RT_GROUP_ICON directory), which the Go linker
// adds to the .exe so Explorer, the taskbar and Alt-Tab show it.
func syso(arch string, sizes []int, draw func(int) image.Image) []byte {
	const (
		rtIcon      = 3
		rtGroupIcon = 14
		langEnUS    = 0x0409
	)
	type res struct {
		id   uint32
		data []byte
	}
	var icons []res
	var grp bytes.Buffer
	binary.Write(&grp, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	for i, n := range sizes {
		img := iconImage(n, draw)
		icons = append(icons, res{uint32(i + 1), img})
		dim := uint8(n)
		if n >= 256 {
			dim = 0
		}
		grp.Write([]byte{dim, dim, 0, 0})
		binary.Write(&grp, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&grp, binary.LittleEndian, uint32(len(img)))
		binary.Write(&grp, binary.LittleEndian, uint16(i+1))
	}
	types := []struct {
		id   uint32
		list []res
	}{{rtIcon, icons}, {rtGroupIcon, []res{{1, grp.Bytes()}}}} // sorted by type ID

	// Layout: root directory, type directories, language directories,
	// data entries, then the data itself.
	dirSize := func(n int) int { return 16 + 8*n }
	nres := 0
	off := dirSize(len(types))
	typeOff := make([]int, len(types))
	for i, t := range types {
		typeOff[i] = off
		off += dirSize(len(t.list))
		nres += len(t.list)
	}
	langOff := off
	off += nres * dirSize(1)
	entryOff := off
	off += nres * 16
	dataOff := make([]int, 0, nres)
	for _, t := range types {
		for _, r := range t.list {
			off = (off + 7) &^ 7
			dataOff = append(dataOff, off)
			off += len(r.data)
		}
	}
	sect := make([]byte, (off+7)&^7)
	le := binary.LittleEndian
	dir := func(at, n int) { le.PutUint16(sect[at+14:], uint16(n)) } // all entries are numeric IDs
	ent := func(at int, id uint32, target int, sub bool) {
		le.PutUint32(sect[at:], id)
		t := uint32(target)
		if sub {
			t |= 1 << 31 // points to a subdirectory
		}
		le.PutUint32(sect[at+4:], t)
	}
	var relocs []uint32 // offsets of data-entry RVAs, fixed up by the linker
	dir(0, len(types))
	k := 0
	for i, t := range types {
		ent(16+8*i, t.id, typeOff[i], true)
		dir(typeOff[i], len(t.list))
		for j, r := range t.list {
			lo := langOff + k*dirSize(1)
			eo := entryOff + k*16
			ent(typeOff[i]+16+8*j, r.id, lo, true)
			dir(lo, 1)
			ent(lo+16, langEnUS, eo, false)
			le.PutUint32(sect[eo:], uint32(dataOff[k])) // section offset; the linker adds the section's RVA
			le.PutUint32(sect[eo+4:], uint32(len(r.data)))
			relocs = append(relocs, uint32(eo))
			copy(sect[dataOff[k]:], r.data)
			k++
		}
	}

	var machine, relType uint16
	switch arch {
	case "amd64":
		machine, relType = 0x8664, 0x0003 // IMAGE_REL_AMD64_ADDR32NB
	case "386":
		machine, relType = 0x014c, 0x0007 // IMAGE_REL_I386_DIR32NB
	case "arm64":
		machine, relType = 0xaa64, 0x0002 // IMAGE_REL_ARM64_ADDR32NB
	}
	const hdr, sectHdr = 20, 40
	relAt := hdr + sectHdr + len(sect)
	symAt := relAt + 10*len(relocs)
	var b bytes.Buffer
	binary.Write(&b, le, struct {
		Machine              uint16
		NumberOfSections     uint16
		TimeDateStamp        uint32
		PointerToSymbolTable uint32
		NumberOfSymbols      uint32
		SizeOfOptionalHeader uint16
		Characteristics      uint16
	}{machine, 1, 0, uint32(symAt), 1, 0, 0})
	binary.Write(&b, le, struct {
		Name                 [8]byte
		VirtualSize          uint32
		VirtualAddress       uint32
		SizeOfRawData        uint32
		PointerToRawData     uint32
		PointerToRelocations uint32
		PointerToLineNumbers uint32
		NumberOfRelocations  uint16
		NumberOfLineNumbers  uint16
		Characteristics      uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(sect)), hdr + sectHdr, uint32(relAt), 0, uint16(len(relocs)), 0,
		0x40000040}) // initialized data, readable
	b.Write(sect)
	for _, r := range relocs {
		binary.Write(&b, le, r)
		binary.Write(&b, le, uint32(0)) // symbol 0: the .rsrc section
		binary.Write(&b, le, relType)
	}
	b.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	binary.Write(&b, le, uint32(0)) // value
	binary.Write(&b, le, int16(1))  // section number
	binary.Write(&b, le, uint16(0)) // type
	b.Write([]byte{3, 0})           // static, no aux symbols
	binary.Write(&b, le, uint32(4)) // empty string table
	return b.Bytes()
}

// dib encodes a 32-bit bottom-up bitmap with its (unused) AND mask, as .ico expects.
func dib(img *image.NRGBA) []byte {
	n := img.Rect.Dx()
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, struct {
		Size            uint32
		W, H            int32
		Planes, Bits    uint16
		Compression     uint32
		ImageSize       uint32
		XPPM, YPPM      int32
		Used, Important uint32
	}{40, int32(n), int32(2 * n), 1, 32, 0, 0, 0, 0, 0, 0})
	for y := n - 1; y >= 0; y-- {
		for x := 0; x < n; x++ {
			c := img.NRGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	row := ((n + 31) / 32) * 4
	b.Write(make([]byte, row*n)) // AND mask: all zero, alpha does the work
	return b.Bytes()
}

func pngBytes(img image.Image) []byte {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	must(enc.Encode(&b, img))
	return b.Bytes()
}

func write(path string, b []byte) {
	must(os.WriteFile(filepath.FromSlash(path), b, 0o644))
	log.Printf("wrote %s (%d bytes)", path, len(b))
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
