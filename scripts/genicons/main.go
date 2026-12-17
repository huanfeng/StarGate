// Command genicons renders the tray icons (one colour per state) into
// internal/tray/icons. Run: go run ./scripts/genicons internal/tray/icons
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

type pt struct{ x, y float64 }

// The glyph of web/public favicon (24-unit grid): a fork with two arrow heads.
func glyph() [][]pt {
	bez := func(p0, p1, p2, p3 pt) []pt {
		var o []pt
		for i := 0; i <= 16; i++ {
			t := float64(i) / 16
			u := 1 - t
			o = append(o, pt{
				u*u*u*p0.x + 3*u*u*t*p1.x + 3*u*t*t*p2.x + t*t*t*p3.x,
				u*u*u*p0.y + 3*u*u*t*p1.y + 3*u*t*t*p2.y + t*t*t*p3.y})
		}
		return o
	}
	up := append(bez(pt{8, 12}, pt{11.5, 12}, pt{12.5, 6}, pt{17, 6}), pt{20, 6})
	dn := append(bez(pt{8, 12}, pt{11.5, 12}, pt{12.5, 18}, pt{17, 18}), pt{20, 18})
	return [][]pt{
		{{3, 12}, {8, 12}}, up, dn,
		{{18, 3.5}, {20.5, 6}, {18, 8.5}},
		{{18, 15.5}, {20.5, 18}, {18, 20.5}},
	}
}

func segDist(p, a, b pt) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = math.Max(0, math.Min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/l))
	}
	return math.Hypot(p.x-(a.x+t*dx), p.y-(a.y+t*dy))
}

func rrect(x, y, s, r float64) bool { // inside a rounded square of side s
	cx, cy := math.Abs(x-s/2)-(s/2-r), math.Abs(y-s/2)-(s/2-r)
	if cx <= 0 || cy <= 0 {
		return x >= 0 && y >= 0 && x <= s && y <= s
	}
	return math.Hypot(cx, cy) <= r
}

func render(size int, c1, c2 color.RGBA) *image.NRGBA {
	const ss = 4
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	g := glyph()
	k := float64(size) / 32
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var r, gg, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + (float64(sx)+.5)/ss) / k
					y := (float64(py) + (float64(sy)+.5)/ss) / k
					if !rrect(x, y, 32, 8) {
						continue
					}
					t := (x + y) / 64
					cr := float64(c1.R)*(1-t) + float64(c2.R)*t
					cg := float64(c1.G)*(1-t) + float64(c2.G)*t
					cb := float64(c1.B)*(1-t) + float64(c2.B)*t
					gx, gy := (x-4.4)/0.966, (y-4.4)/0.966
					for _, line := range g {
						for i := 0; i+1 < len(line); i++ {
							if segDist(pt{gx, gy}, line[i], line[i+1]) <= 1.3 {
								cr, cg, cb = 255, 255, 255
							}
						}
					}
					r, gg, b, a = r+cr, gg+cg, b+cb, a+1
				}
			}
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(gg / a), uint8(b / a), uint8(255 * a / (ss * ss))})
			}
		}
	}
	return img
}

func ico(c1, c2 color.RGBA) []byte {
	sizes := []int{16, 20, 24, 32, 40, 48, 64}
	var pngs [][]byte
	for _, s := range sizes {
		var b bytes.Buffer
		_ = png.Encode(&b, render(s, c1, c2))
		pngs = append(pngs, b.Bytes())
	}
	var out bytes.Buffer
	w := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	w([]uint16{0, 1, uint16(len(sizes))})
	off := 6 + 16*len(sizes)
	for i, s := range sizes {
		out.Write([]byte{byte(s), byte(s), 0, 0})
		w([]uint16{1, 32})
		w(uint32(len(pngs[i])))
		w(uint32(off))
		off += len(pngs[i])
	}
	for _, p := range pngs {
		out.Write(p)
	}
	return out.Bytes()
}

func hex(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 255} }

func main() {
	dir := os.Args[1]
	set := map[string][2]color.RGBA{
		"off":   {hex(0x6b, 0x72, 0x80), hex(0xa1, 0xa8, 0xb3)}, // stopped
		"on":    {hex(0x25, 0x63, 0xeb), hex(0x22, 0xbf, 0xd8)}, // running + system proxy
		"local": {hex(0x05, 0x96, 0x69), hex(0x34, 0xd3, 0x99)}, // running, local port only
		"tun":   {hex(0x7c, 0x3a, 0xed), hex(0xd9, 0x46, 0xef)}, // TUN
		"warn":  {hex(0xdc, 0x26, 0x26), hex(0xf5, 0x9e, 0x0b)}, // error
	}
	for name, c := range set {
		if err := os.WriteFile(filepath.Join(dir, name+".ico"), ico(c[0], c[1]), 0o644); err != nil {
			panic(err)
		}
	}
}
