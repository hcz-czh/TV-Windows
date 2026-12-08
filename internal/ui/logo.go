package ui

import (
	"bytes"
	_ "embed"
	"image/png"

	"github.com/egoist/mygo/ui"
)

// logoSVG is the app's mark: a television set with a play triangle, drawn
// as vectors so it stays sharp in the title bar, the taskbar and at any
// size the window asks for.
//
//go:embed assets/logo.svg
var logoSVG []byte

// logo is the parsed mark, parsed once at start rather than in a view.
var logo = ui.MustParseSVG(logoSVG)

// iconSizes are the pixel sizes the window icon is rendered at. Windows
// picks the closest one for the title bar, the taskbar button and the
// Alt-Tab entry, which are three different sizes on a HiDPI display.
var iconSizes = []int{16, 32, 48, 64, 128, 256}

// Logo returns the app's mark for a view to draw.
func Logo() *ui.SVG { return logo }

// IconPNG renders the mark as a PNG, the only format the window icon
// accepts, at the largest size iconSizes lists.
//
// The largest one is enough: Windows scales a single icon down itself, and
// the mark is flat enough that the scaled copies stay clean.
func IconPNG() ([]byte, error) {
	img := logo.Image(256, 256, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
