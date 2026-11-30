package main

import (
	"image/color"
	"testing"
)

func TestOnlyPaletteColors(t *testing.T) {
	ok := map[color.NRGBA]bool{}
	for _, c := range Palette {
		ok[c] = true
	}
	for _, p := range []Pose{Happy, Racing, Sleeping} {
		g := Draw(p)
		for y := range g {
			for x := range g[y] {
				if !ok[g[y][x]] {
					t.Fatalf("%s: (%d,%d) %v is not in the palette", p, x, y, g[y][x])
				}
			}
		}
	}
}

func TestPosesDifferAndAreStable(t *testing.T) {
	first, second := Draw(Happy), Draw(Happy)
	if first != second {
		t.Fatal("drawing is not deterministic")
	}
	if Draw(Happy) == Draw(Sleeping) || Draw(Happy) == Draw(Racing) {
		t.Fatal("poses must differ")
	}
}

func TestImageScale(t *testing.T) {
	img := Image(Draw(Happy), 8)
	if b := img.Bounds(); b.Dx() != 256 || b.Dy() != 256 {
		t.Fatalf("bounds %v", b)
	}
	g := Draw(Happy)
	if img.NRGBAAt(15*8+7, 8*8+3) != g[8][15] {
		t.Fatal("scaled pixel does not match the grid")
	}
}
