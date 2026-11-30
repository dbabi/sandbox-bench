// Command pip draws Pip, the sandbox-bench mascot, as pixel art on a 32x32 grid and
// writes scaled PNGs. Every pixel comes from the palette below, so the art is exact
// and the same on every run.
//
//	go run ./mascot/tools/pip -out mascot
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const size = 32

// Palette: eleven colors and transparent.
var (
	clear     = color.NRGBA{}
	ink       = hex(0x1f2340) // outline, eyes, mouth, tick marks
	rim       = hex(0xf2b84b) // gold case
	rimShade  = hex(0xc9892e) // lower-right of the case, button sides
	dial      = hex(0xfdf6e3) // face
	dialShade = hex(0xe8dcc0) // lower rim of the face
	hand      = hex(0xe8505b) // the second hand
	cheek     = hex(0xff9fb2)
	sand      = hex(0xf0d58c)
	sandShade = hex(0xd4b264)
	feet      = hex(0x2fa39a)
	glint     = hex(0xffffff)
)

// Palette lists every color Pip may use.
var Palette = []color.NRGBA{clear, ink, rim, rimShade, dial, dialShade, hand, cheek, sand, sandShade, feet, glint}

func hex(v uint32) color.NRGBA {
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff}
}

// Pose picks the face and the props.
type Pose string

const (
	Happy    Pose = "happy"    // the main pose
	Racing   Pose = "racing"   // speed lines: a cold start
	Sleeping Pose = "sleeping" // eyes shut, Zs: an idle sandbox in a density run
)

type canvas struct{ px [size][size]color.NRGBA }

func (c *canvas) set(x, y int, col color.NRGBA) {
	if x >= 0 && y >= 0 && x < size && y < size {
		c.px[y][x] = col
	}
}

func (c *canvas) rect(x0, y0, x1, y1 int, col color.NRGBA) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c.set(x, y, col)
		}
	}
}

// Draw returns the 32x32 grid for a pose.
func Draw(p Pose) [size][size]color.NRGBA {
	var c canvas
	const cx, cy = 15.5, 14.5

	// Sand mound under the feet: a flat ellipse cut off by the bottom edge.
	for y := 26; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := (float64(x)-15.5)/14, (float64(y)-31)/5
			d := dx*dx + dy*dy
			switch {
			case d <= 0.78:
				c.set(x, y, sand)
			case d <= 1:
				c.set(x, y, sandShade)
			}
		}
	}
	for _, g := range [][2]int{{6, 30}, {10, 29}, {22, 30}, {25, 29}, {17, 31}, {13, 31}} {
		c.set(g[0], g[1], sandShade)
	}

	// Legs and feet.
	for _, lx := range []int{12, 19} {
		c.rect(lx, 24, lx, 25, ink)
	}
	for _, fx := range []int{10, 17} {
		c.rect(fx, 26, fx+4, 29, ink)
		c.rect(fx+1, 27, fx+3, 28, feet)
		c.set(fx+1, 27, glint)
	}

	// Crown and stem on top, side buttons at 10 and 2 o'clock.
	c.rect(13, 0, 18, 2, ink)
	c.rect(14, 1, 17, 1, rim)
	c.rect(15, 3, 16, 3, ink)
	for _, b := range [][2]int{{6, 5}, {23, 5}} {
		c.rect(b[0], b[1], b[0]+2, b[1]+2, ink)
		c.set(b[0]+1, b[1]+1, rimShade)
	}

	// Case and face: rings by distance from the center.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			d := math.Hypot(dx, dy)
			switch {
			case d <= 7.6:
				if dx+dy > 8.5 {
					c.set(x, y, dialShade)
				} else {
					c.set(x, y, dial)
				}
			case d <= 9.6:
				if dx+dy > 4 {
					c.set(x, y, rimShade)
				} else {
					c.set(x, y, rim)
				}
			case d <= 10.7:
				c.set(x, y, ink)
			}
		}
	}
	// Glint on the case, tick marks at 3 and 9 o'clock.
	c.set(9, 9, glint)
	c.set(10, 8, glint)
	c.set(22, 14, ink)
	c.set(22, 15, ink)
	c.set(9, 14, ink)
	c.set(9, 15, ink)

	// The second hand points at 12: it is also Pip's tuft.
	c.rect(15, 8, 16, 10, hand)
	c.set(15, 7, hand)

	// Face.
	switch p {
	case Sleeping:
		c.rect(11, 14, 13, 14, ink)
		c.rect(18, 14, 20, 14, ink)
		c.rect(15, 18, 16, 18, ink)
	default:
		for _, ex := range []int{12, 18} {
			c.rect(ex, 13, ex+1, 15, ink)
			c.set(ex, 13, glint)
		}
		c.set(14, 17, ink)
		c.set(15, 18, ink)
		c.set(16, 18, ink)
		c.set(17, 17, ink)
	}
	c.set(11, 17, cheek)
	c.set(20, 17, cheek)

	// Props.
	switch p {
	case Racing:
		for i, y := range []int{10, 14, 18} {
			c.rect(i%2, y, 3-i%2, y, ink)
		}
	case Sleeping:
		c.rect(25, 0, 27, 0, ink) // big Z
		c.set(26, 1, ink)
		c.rect(25, 2, 27, 2, ink)
		c.rect(29, 4, 31, 4, ink) // second Z
		c.set(30, 5, ink)
		c.rect(29, 6, 31, 6, ink)
	}
	return c.px
}

// Image scales a grid by an integer factor with no smoothing.
func Image(g [size][size]color.NRGBA, scale int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size*scale, size*scale))
	for y := range size * scale {
		for x := range size * scale {
			img.SetNRGBA(x, y, g[y/scale][x/scale])
		}
	}
	return img
}

func write(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func main() {
	out := flag.String("out", "mascot", "output directory")
	flag.Parse()
	for _, p := range []Pose{Happy, Racing, Sleeping} {
		if err := write(filepath.Join(*out, fmt.Sprintf("pip-%s.png", p)), Image(Draw(p), 8)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := write(filepath.Join(*out, "pip-icon-64.png"), Image(Draw(Happy), 2)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
