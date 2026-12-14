package main

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"
)

// Feeds a saved raw frame (RAW=path, 960x720 BGRX) through the viewfinder path; writes OUT png. PC only.
func TestRotate(t *testing.T) {
	raw, err := os.ReadFile(os.Getenv("RAW"))
	if err != nil {
		t.Skip("no RAW")
	}
	d := &Display{W: 720, H: 1440, Pitch: 720 * 4}
	d.Shadow = make([]byte, d.Pitch*d.H)
	c := &Canvas{d: d}
	view := image.Rect(0, 0, 720, 960)
	w := wb{r: 1, b: 1, soft: 1}
	var l [3][256]byte
	var st *stats
	for range 20 { // let AWB settle; soft gain stands in for AE
		w.lut(&l)
		t0 := time.Now()
		st = rotateInto(c, view, raw, 960*4, 270, true, &l)
		if time.Since(t0) > 0 {
			t.Logf("rotate %v  G %.1f", time.Since(t0), st.g)
		}
		w.update(st)
		w.soft = min(8, aeTarget/st.g)
	}
	img := image.NewRGBA(image.Rect(0, 0, 720, 960))
	for i := range 720 * 960 {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = d.Shadow[i*4+2], d.Shadow[i*4+1], d.Shadow[i*4], 255
	}
	f, _ := os.Create(os.Getenv("OUT"))
	defer f.Close()
	png.Encode(f, img)
}
