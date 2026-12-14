package main

import (
	"image"
	"image/color"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Canvas draws into the Display's Shadow (normal RAM). Every drawing call records damage,
// which the next Flip copies to the screen.
type Canvas struct {
	d      *Display
	Damage []image.Rectangle
	row    []byte // scratch row for Fill
}

func (c *Canvas) Bounds() image.Rectangle { return image.Rect(0, 0, c.d.W, c.d.H) }

// Fill paints a rectangle: build one row of pixels, then copy it down.
func (c *Canvas) Fill(r image.Rectangle, col color.RGBA) {
	r = r.Intersect(c.Bounds())
	if r.Empty() {
		return
	}
	c.Damage = append(c.Damage, r)
	n := r.Dx() * 4
	if cap(c.row) < n {
		c.row = make([]byte, n)
	}
	row := c.row[:n]
	row[0], row[1], row[2], row[3] = col.B, col.G, col.R, 255
	for filled := 4; filled < n; filled *= 2 {
		copy(row[filled:], row[:filled])
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		o := y*c.d.Pitch + r.Min.X*4
		copy(c.d.Shadow[o:o+n], row)
	}
}

// glyph is one character rendered once to an alpha mask.
type glyph struct {
	mask   []byte
	w, h   int
	dx, dy int // mask top-left relative to (pen x, baseline)
	adv    int
}

// Font renders each character once and reuses it (the slow font code runs only on first use).
type Font struct {
	face            font.Face
	cache           map[rune]*glyph
	Ascent, Descent int
}

func NewFont(size float64) *Font {
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		panic(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err)
	}
	m := face.Metrics()
	return &Font{face: face, cache: map[rune]*glyph{}, Ascent: m.Ascent.Ceil(), Descent: m.Descent.Ceil()}
}

func (f *Font) Height() int { return f.Ascent + f.Descent }

func (f *Font) glyph(r rune) *glyph {
	if g, ok := f.cache[r]; ok {
		return g
	}
	dr, mask, mp, adv, ok := f.face.Glyph(fixed.P(0, 0), r)
	if !ok {
		dr, mask, mp, adv, _ = f.face.Glyph(fixed.P(0, 0), '?')
	}
	g := &glyph{w: dr.Dx(), h: dr.Dy(), dx: dr.Min.X, dy: dr.Min.Y, adv: adv.Round()}
	g.mask = make([]byte, g.w*g.h)
	for y := 0; y < g.h; y++ {
		for x := 0; x < g.w; x++ {
			_, _, _, a := mask.At(mp.X+x, mp.Y+y).RGBA()
			g.mask[y*g.w+x] = byte(a >> 8)
		}
	}
	f.cache[r] = g
	return g
}

func (f *Font) Width(s string) int {
	w := 0
	for _, r := range s {
		w += f.glyph(r).adv
	}
	return w
}

func (f *Font) Adv(r rune) int { return f.glyph(r).adv }

// Text draws s at pen x with the given baseline, blending fg onto a known solid bg
// (so we never read pixels back). Returns the pen x after the last character.
func (c *Canvas) Text(f *Font, x, baseline int, fg, bg color.RGBA, s string) int {
	x0 := x
	W, H, P, pix := c.d.W, c.d.H, c.d.Pitch, c.d.Shadow
	for _, r := range s {
		g := f.glyph(r)
		gx, gy := x+g.dx, baseline+g.dy
		for yy := 0; yy < g.h; yy++ {
			py := gy + yy
			if py < 0 || py >= H {
				continue
			}
			m := g.mask[yy*g.w : (yy+1)*g.w]
			for xx, a := range m {
				px := gx + xx
				if a == 0 || px < 0 || px >= W {
					continue
				}
				i := py*P + px*4
				if a == 255 {
					pix[i], pix[i+1], pix[i+2] = fg.B, fg.G, fg.R
					continue
				}
				pix[i] = blend(bg.B, fg.B, a)
				pix[i+1] = blend(bg.G, fg.G, a)
				pix[i+2] = blend(bg.R, fg.R, a)
			}
		}
		x += g.adv
	}
	c.Damage = append(c.Damage, image.Rect(x0-4, baseline-f.Ascent, x+4, baseline+f.Descent))
	return x
}

func blend(bg, fg, a byte) byte {
	return byte((int(bg)*(255-int(a)) + int(fg)*int(a)) / 255)
}
