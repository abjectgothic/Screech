package main

import (
	"bytes"
	_ "embed"
	"image/color"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

//go:embed assets/Barlow-Medium.ttf
var medTTF []byte

//go:embed assets/Barlow-SemiBold.ttf
var boldTTF []byte

//go:embed assets/JetBrainsMono-Medium.ttf
var monoTTF []byte

func face(b []byte) *text.GoTextFaceSource {
	s, err := text.NewGoTextFaceSource(bytes.NewReader(b))
	if err != nil {
		panic(err)
	}
	return s
}

var med, bold, mono = face(medTTF), face(boldTTF), face(monoTTF)

func rgb(h uint32) color.RGBA { return color.RGBA{uint8(h >> 16), uint8(h >> 8), uint8(h), 255} }

var (
	cBG    = rgb(0x17191C)
	cPanel = rgb(0x212429)
	cHover = rgb(0x2C3037)
	cLine  = rgb(0x3A3F48)
	cText  = rgb(0xF1EFE9)
	cDim   = rgb(0xA3A8B0)
	cTC    = rgb(0xFF7A3D) // timecode
	cMusic = rgb(0x7CC7D9) // music
	cGood  = rgb(0x8FD694)
	cBad   = rgb(0xFF8E8E)
)

type rect struct{ x, y, w, h float64 }

func (r rect) has(x, y float64) bool { return x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h }

// canvas draws in 960x640 units, scaled to the real pixels so it stays sharp.
type canvas struct {
	im     *ebiten.Image
	s      float64
	ox, oy float64
}

func (c canvas) box(r rect, rad float64, col color.Color) {
	var p vector.Path
	x, y, w, h, q := float32(c.ox+r.x*c.s), float32(c.oy+r.y*c.s), float32(r.w*c.s), float32(r.h*c.s), float32(rad*c.s)
	p.MoveTo(x+q, y)
	p.ArcTo(x+w, y, x+w, y+h, q)
	p.ArcTo(x+w, y+h, x, y+h, q)
	p.ArcTo(x, y+h, x, y, q)
	p.ArcTo(x, y, x+w, y, q)
	p.Close()
	op := &vector.DrawPathOptions{AntiAlias: true}
	op.ColorScale.ScaleWithColor(col)
	vector.FillPath(c.im, &p, nil, op)
}

func (c canvas) frame(r rect, rad, t float64, line, fill color.Color) {
	c.box(r, rad, line)
	c.box(rect{r.x + t, r.y + t, r.w - 2*t, r.h - 2*t}, rad-t, fill)
}

func (c canvas) fill(r rect, col color.Color) {
	vector.FillRect(c.im, float32(c.ox+r.x*c.s), float32(c.oy+r.y*c.s), float32(r.w*c.s), float32(r.h*c.s), col, false)
}

func width(f *text.GoTextFaceSource, size float64, s string) float64 {
	return text.Advance(s, &text.GoTextFace{Source: f, Size: size})
}

// clip shortens s with an ellipsis in the middle so it fits.
func clip(f *text.GoTextFaceSource, size, w float64, s string) string {
	if width(f, size, s) <= w {
		return s
	}
	r := []rune(s)
	for n := len(r) - 1; n > 2; n-- {
		t := string(r[:n-n/3]) + "…" + string(r[len(r)-n/3:])
		if width(f, size, t) <= w {
			return t
		}
	}
	return "…"
}

// text draws s vertically centred on y. align: 0 left, .5 centre, 1 right.
func (c canvas) text(f *text.GoTextFaceSource, size, x, y, align float64, col color.Color, s string) {
	op := &text.DrawOptions{}
	op.GeoM.Translate(c.ox+x*c.s, c.oy+y*c.s)
	op.ColorScale.ScaleWithColor(col)
	op.PrimaryAlign = []text.Align{text.AlignStart, text.AlignCenter, text.AlignEnd}[int(align*2)]
	op.SecondaryAlign = text.AlignCenter
	text.Draw(c.im, s, &text.GoTextFace{Source: f, Size: size * c.s}, op)
}
