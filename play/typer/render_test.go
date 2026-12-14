package main

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"
)

// Renders the app in RAM (no DRM) to a PNG and times key presses. Run on the PC: go test -run Render -v
func TestRender(t *testing.T) {
	d := &Display{W: 720, H: 1440, Pitch: 720 * 4}
	d.Shadow = make([]byte, d.Pitch*d.H)
	a := &app{c: &Canvas{d: d}, face: NewFont(44), small: NewFont(24), lines: [][]rune{nil}, pressed: map[int]*Key{}}
	a.textArea = image.Rect(0, 0, d.W, d.H/2)
	a.status = image.Rect(0, d.H/2, d.W, d.H/2+40)
	a.kb = NewKeyboard(image.Rect(0, d.H/2+40, d.W, d.H))
	a.c.Fill(a.textArea, textBg)
	a.redrawRows(0, a.fit())
	a.drawStatus()
	a.kb.Draw(a.c)
	var worst time.Duration
	for i := 0; i < 400; i++ {
		k := &a.kb.Keys[i%26]
		t0 := time.Now()
		a.press(k)
		worst = max(worst, time.Since(t0))
	}
	for i := 0; i < 5; i++ {
		a.press(&a.kb.Keys[len(a.kb.Keys)-4]) // Del? whatever: just exercise
	}
	t.Logf("lines %d, worst press %v (PC speed)", len(a.lines), worst)
	img := image.NewRGBA(image.Rect(0, 0, d.W, d.H))
	for i := 0; i < d.W*d.H; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = d.Shadow[i*4+2], d.Shadow[i*4+1], d.Shadow[i*4], 255
	}
	f, _ := os.Create(os.Getenv("OUT"))
	defer f.Close()
	png.Encode(f, img)
}
