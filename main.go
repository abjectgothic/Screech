// Screech puts timecode on one audio channel and a mono mix on the other.
package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"log"
	"os"

	"github.com/hajimehoshi/ebiten/v2"
)

//go:embed assets/icon.png
var iconPNG []byte

var version = "dev"

const baseW, baseH = 960, 640

func main() {
	a := newApp()
	// Files dropped on the program icon, or passed on the command line.
	a.add(os.Args[1:])
	ebiten.SetWindowTitle("Screech")
	ebiten.SetWindowSize(baseW, baseH)
	ebiten.SetWindowSizeLimits(baseW*3/4, baseH*3/4, -1, -1)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	ebiten.SetTPS(30)
	if im, err := png.Decode(bytes.NewReader(iconPNG)); err == nil {
		ebiten.SetWindowIcon([]image.Image{im})
	}
	if err := ebiten.RunGame(a); err != nil {
		log.Fatal(err)
	}
}
