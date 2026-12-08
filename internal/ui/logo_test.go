package ui

import (
	"bytes"
	"image/png"
	"testing"
)

func TestLogoParses(t *testing.T) {
	w, h := logo.Size()
	if w <= 0 || h <= 0 {
		t.Fatalf("logo size %vx%v", w, h)
	}
	// The mark is drawn from plain shapes and gradients only; anything
	// listed as unsupported would be missing from the icon.
	if unsupported := logo.Unsupported(); len(unsupported) > 0 {
		t.Fatalf("logo uses unsupported features: %v", unsupported)
	}
}

func TestIconPNGIsAPNG(t *testing.T) {
	data, err := IconPNG()
	if err != nil {
		t.Fatalf("IconPNG: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := img.Bounds().Dx(); got != 256 {
		t.Fatalf("icon width %d, want 256", got)
	}
	// A blank icon would decode fine and show nothing, so check that some
	// pixels differ from the transparent corner.
	corner := img.At(0, 0)
	center := img.At(128, 128)
	r1, g1, b1, a1 := corner.RGBA()
	r2, g2, b2, a2 := center.RGBA()
	if r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2 {
		t.Fatal("icon is a flat colour")
	}
}
