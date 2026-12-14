package main

// Photo mode: one raw frame (rawgrab, ISP bypassed) developed on the CPU with the recipe David
// picked blind on the PC (develop). Sensor data comes from the tuning files (see develop).
// Overrides: EXP (µs), GAIN. WB=grey (default), wall, or R,B gains.

import (
	"bufio"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type photoResult struct {
	img        *image.RGBA // upright portrait, not mirrored
	path       string
	capT, devT time.Duration
	err        error
}

func takePhoto(n, expUs int, g float64) photoResult { return takePhotoThen(n, "1", 270, expUs, g, nil) }

// takePhotoThen takes a photo with camera index cam ("1".."); rot = clockwise turn to upright (90/270).
// It calls afterCapture (if set) once the raw frame is taken, before developing.
func takePhotoThen(n int, cam string, rot, expUs int, g float64, afterCapture func()) (r photoResult) {
	exp, gain, wb := os.Getenv("EXP"), os.Getenv("GAIN"), os.Getenv("WB")
	if exp == "" {
		exp = fmt.Sprint(expUs)
	}
	if gain == "" {
		gain = fmt.Sprintf("%.2f", g)
	}
	if wb == "" {
		wb = "grey"
	}
	dir := "/tmp/snap"
	os.RemoveAll(dir)
	if r.err = os.MkdirAll(dir, 0o755); r.err != nil {
		return
	}
	t0 := time.Now()
	out, err := exec.Command("./rawgrab", cam, dir, "1", exp+":"+gain).CombinedOutput()
	r.capT = time.Since(t0)
	if afterCapture != nil {
		afterCapture()
	}
	raws, _ := filepath.Glob(dir + "/*.raw")
	if err != nil || len(raws) != 1 {
		r.err = fmt.Errorf("rawgrab: %v %s", err, tail(out))
		return
	}
	var expMs float64
	fmt.Sscan(exp, &expMs)
	ppm := fmt.Sprintf("/tmp/photo-%d.ppm", n)
	t0 = time.Now()
	out, err = exec.Command("./develop", raws[0], fmt.Sprint(expMs/1000), gain, ppm, wb).CombinedOutput()
	r.devT = time.Since(t0)
	os.Stdout.Write(out)
	if err != nil {
		r.err = fmt.Errorf("develop: %v %s", err, tail(out))
		return
	}
	src, err := readPPM(ppm)
	os.Remove(ppm)
	if err != nil {
		r.err = err
		return
	}
	// sensor orientation -> upright portrait, same rotation as the live view, no mirror
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	up := image.NewRGBA(image.Rect(0, 0, sh, sw))
	for dy := range sw {
		for dx := range sh {
			sx, sy := sw-1-dy, dx
			if rot == 90 {
				sx, sy = dy, sh-1-dx
			}
			si := sy*src.Stride + sx*4
			di := dy*up.Stride + dx*4
			copy(up.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	r.img = up
	r.path = fmt.Sprintf("/tmp/photo-%d.jpg", n)
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		r.err = err
		return
	}
	defer f.Close()
	r.err = jpeg.Encode(f, up, &jpeg.Options{Quality: 95})
	return
}

func tail(b []byte) string {
	if len(b) > 200 {
		b = b[len(b)-200:]
	}
	return string(b)
}

func readPPM(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	var w, h, max int
	if _, err := fmt.Fscanf(br, "P6\n%d %d\n%d\n", &w, &h, &max); err != nil {
		return nil, fmt.Errorf("ppm header: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	row := make([]byte, w*3)
	for y := range h {
		if _, err := io.ReadFull(br, row); err != nil {
			return nil, err
		}
		for x := range w {
			o := y*img.Stride + x*4
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = row[x*3], row[x*3+1], row[x*3+2], 255
		}
	}
	return img, nil
}

// showPhoto scales the upright photo into the view (box average) and writes BGRX to the shadow.
func showPhoto(c *Canvas, view image.Rectangle, img *image.RGBA) {
	vw, vh := view.Dx(), view.Dy()
	iw, ih := img.Bounds().Dx(), img.Bounds().Dy()
	dst, pitch := c.d.Shadow, c.d.Pitch
	for dy := range vh {
		y0, y1 := dy*ih/vh, max((dy+1)*ih/vh, dy*ih/vh+1)
		out := dst[(view.Min.Y+dy)*pitch+view.Min.X*4:]
		for dx := range vw {
			x0, x1 := dx*iw/vw, max((dx+1)*iw/vw, dx*iw/vw+1)
			var r, g, b, n int
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					o := y*img.Stride + x*4
					r += int(img.Pix[o])
					g += int(img.Pix[o+1])
					b += int(img.Pix[o+2])
					n++
				}
			}
			out[dx*4], out[dx*4+1], out[dx*4+2] = byte(b/n), byte(g/n), byte(r/n)
		}
	}
	c.Damage = append(c.Damage, view)
}
