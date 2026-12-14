// cam: throwaway experiment. Live camera viewfinder straight to the panel, with our own
// auto-exposure, white balance and gamma. Usage: sudo ./cam [lc] [front|rear]   (Ctrl-C to quit)
// With "lc", frames come from libcamera instead (see lc.go); with "live", from livegrab: raw frames
// developed on the CPU with the photo recipe.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const (
	camW, camH = 960, 720 // resizer output (landscape, 4:3); rotated it fills 720x960 on screen
	aeTarget   = 45.0     // mean linear green we aim for (~18% grey; after gamma ≈ 118/255)
	contrast   = 0.35     // S-curve strength (0 = plain gamma)
	saturation = 1.35     // push colours away from grey (1 = none)
	wbStrength = 0.85     // correct 85% of the colour cast: warm rooms stay a bit warm
	blackPct   = 0.01     // darkest 1% of pixels = black
)

var (
	barBg = color.RGBA{20, 20, 24, 255}
	barFg = color.RGBA{180, 220, 180, 255}
)

// ctrl is one sensor control with its range.
type ctrl struct {
	id          uint32
	v, min, max int32 // min: for gains this is the driver default (= 1x), never go below
}

// ae: auto-exposure. Brighter: exposure time first (no noise), then analogue gain, then digital.
// Darker: the reverse order.
type ae struct {
	exp, again, dgain ctrl
	soft              float64 // extra gain in our lookup table once the sensor is maxed out
	wait              int     // frames to wait for the sensor to apply the last change
}

// gammaTab maps linear 0..1023 (10-bit headroom so WB gains >1 don't clip early) to sRGB-ish 0..255.
var gammaTab [1024]byte

func init() {
	for i := range gammaTab {
		v := float64(i) / 1023
		x := math.Pow(v, 1/2.2)                       // gamma: linear sensor -> perceptual
		x = x*(1-contrast) + contrast*(3*x*x-2*x*x*x) // S-curve: darker darks, brighter brights
		gammaTab[i] = byte(math.Round(255 * x))
	}
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "app" {
		d, err := OpenDisplay()
		must(err)
		runApp(d, "front")
		return
	}
	useLC := len(args) > 0 && (args[0] == "lc" || args[0] == "live")
	live := useLC && args[0] == "live"
	if useLC {
		args = args[1:]
	}
	which := "front"
	if len(args) > 0 {
		which = args[0]
	}
	cfg, ok := cameras[which]
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: cam [front|rear]")
		os.Exit(2)
	}
	d, err := OpenDisplay()
	must(err)
	if useLC {
		runLC(d, which, live)
		return
	}
	cam, err := OpenCamera(cfg, camW, camH)
	must(err)

	// Slow the sensor to ~15 fps: frame lines = height + vblank, and exposure can't exceed a frame.
	must(cam.SetCtrl(cidVBlank, int32(cfg.SH)*21/10))
	a := ae{exp: ctrl{id: cidExposure}, again: ctrl{id: cidAnalogueGain}, dgain: ctrl{id: cidDigitalGain}, soft: 1}
	for _, c := range []*ctrl{&a.exp, &a.again, &a.dgain} {
		var def int32
		c.min, c.max, def, err = cam.CtrlRange(c.id)
		must(err)
		if c.id != cidExposure {
			c.min = def // gains: default is 1x (ov8858 analogue 128, digital 512); 0 would be black
		}
	}
	// Start from a known state: longest exposure, gains at 1x.
	a.exp.v, a.again.v, a.dgain.v = a.exp.max, a.again.min, a.dgain.min
	for _, c := range []*ctrl{&a.exp, &a.again, &a.dgain} {
		must(cam.SetCtrl(c.id, c.v))
	}
	fmt.Printf("exposure %d..%d, analogue gain %d..%d, digital gain %d..%d\n",
		a.exp.min, a.exp.max, a.again.min, a.again.max, a.dgain.min, a.dgain.max)

	c := &Canvas{d: d}
	small := NewFont(26)
	view := image.Rect(0, 0, d.W, d.W*camW/camH) // 720x960
	bar := image.Rect(0, view.Max.Y, d.W, d.H)
	c.Fill(c.Bounds(), barBg)
	c.Damage = nil
	must(d.Show())
	must(cam.Start())
	fmt.Println("streaming; Ctrl-C to quit")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	frames := make(chan Frame, 4)
	go func() {
		for {
			f, err := cam.Next()
			if err != nil {
				close(frames)
				return
			}
			frames <- f
		}
	}()
	flips := make(chan time.Time, 4)
	go d.ReadFlips(flips)
	taps := make(chan struct{}, 1)
	if td, err := OpenTouch(d.W, d.H); err == nil {
		go func() {
			for {
				ts, err := td.Read()
				if err != nil {
					return
				}
				for _, t := range ts {
					if !t.Down {
						select {
						case taps <- struct{}{}:
						default:
						}
					}
				}
			}
		}()
	}
	saved := 0

	bootOff := bootNow().Sub(monoNow())     // frame stamps are CLOCK_BOOTTIME, flips CLOCK_MONOTONIC
	local := make([]byte, cam.Stride*cam.H) // cached copy: camera memory is slow to read
	var (
		flipping                    bool
		shown, dropped              int
		inflight                    Frame
		lastLat, copyT, rotT, flipT time.Duration
		st                          *stats
		w                           = wb{r: 1, b: 1, soft: 1}
		lut                         [3][256]byte
		fpsT0                       = time.Now()
		fps                         float64
		fpsN, fpsDrop               int
	)
	quit := func() {
		cam.Stop()
		d.Restore()
		fmt.Printf("\nshown %d frames, dropped %d (display busy)\n", shown, dropped)
		os.Exit(0)
	}
	for {
		select {
		case <-sig:
			quit()
		case <-taps:
			saved++
			name := fmt.Sprintf("/tmp/cam-%d.png", saved)
			if err := savePNG(d, view, name); err != nil {
				fmt.Println("save:", err)
			} else {
				fmt.Println("saved", name)
			}
		case at := <-flips:
			flipping = false
			lastLat = at.Add(bootOff).Sub(inflight.When)
		case f, ok := <-frames:
			if !ok {
				quit()
			}
			if flipping || len(frames) > 0 { // screen busy, or a newer frame is already waiting
				dropped++
				fpsDrop++
				cam.Queue(f.Index)
				continue
			}
			t0 := monoNow()
			parallelCopy(local, cam.bufs[f.Index][:len(local)])
			cam.Queue(f.Index)
			t1 := monoNow()
			w.lut(&lut)
			st = rotateInto(c, view, local, cam.Stride, cfg.Rotate, cfg.Mirror, &lut)
			t2 := monoNow()
			w.update(st)
			a.step(cam, st.g)
			w.soft = a.soft

			fpsN++
			if dt := time.Since(fpsT0); dt >= time.Second {
				fps = float64(fpsN) / dt.Seconds()
				fmt.Printf("%.1f fps (dropped %d/s)  copy %.1f  rotate %.1f  flip %.1f ms  frame->screen %.0f ms  G %.0f  exp %d again %d dgain %d  soft %.1fx  wb r%.2f b%.2f\n",
					fps, fpsDrop, ms(copyT), ms(rotT), ms(flipT), ms(lastLat), st.g, a.exp.v, a.again.v, a.dgain.v, a.soft, w.r, w.b)
				fpsN, fpsDrop, fpsT0 = 0, 0, time.Now()
			}
			copyT, rotT = t1.Sub(t0), t2.Sub(t1)
			c.Fill(bar, barBg)
			c.Text(small, 16, bar.Min.Y+40, barFg, barBg, fmt.Sprintf("%s  %.1f fps  frame->screen %.0f ms", cfg.Name, fps, ms(lastLat)))
			c.Text(small, 16, bar.Min.Y+80, barFg, barBg, fmt.Sprintf("green %.0f (target %.0f)  wb r %.2f b %.2f", st.g, aeTarget, w.r, w.b))
			c.Text(small, 16, bar.Min.Y+120, barFg, barBg, fmt.Sprintf("exp %d/%d  again %d  dgain %d  soft %.1fx", a.exp.v, a.exp.max, a.again.v, a.dgain.v, a.soft))
			c.Text(small, 16, bar.Min.Y+160, barFg, barBg, fmt.Sprintf("cpu: copy %.1f  rotate %.1f  flip %.1f ms", ms(copyT), ms(rotT), ms(flipT)))

			t3 := monoNow()
			must(d.Flip(c.Damage))
			flipT = monoNow().Sub(t3)
			c.Damage = c.Damage[:0]
			flipping, inflight = true, f
			shown++
		}
	}
}

// stats: per-channel histograms of sampled pixels (BGR order), from which we take
// black levels (low percentile) and means for auto-exposure / white balance.
type stats struct {
	hist  [3][256]int
	n     int
	black [3]float64 // value at blackPct
	mean  [3]float64 // mean above black, non-saturated
	g     float64    // mean green above black (AE input)
}

func (s *stats) finish() {
	for ch := range 3 {
		h := &s.hist[ch]
		want, acc := int(float64(s.n)*blackPct), 0
		for v := range 256 {
			acc += h[v]
			if acc > want {
				s.black[ch] = float64(v)
				break
			}
		}
	}
	bl := int(min(s.black[0], s.black[1], s.black[2])) // shared, as in wb.update
	for ch := range 3 {
		h := &s.hist[ch]
		var sum, n int
		for v := bl; v < 250; v++ {
			sum += h[v] * (v - bl)
			n += h[v]
		}
		if n > 0 {
			s.mean[ch] = float64(sum) / float64(n)
		}
	}
	s.g = s.mean[1]
}

// wb holds the processing state: white-balance gains, smoothed black levels, software gain.
type wb struct {
	r, b, soft float64
	black      [3]float64
}

// lut builds per-channel tables: (value - black) * white balance * soft gain -> gamma + contrast.
func (w wb) lut(l *[3][256]byte) {
	pr := 1 + (w.r-1)*wbStrength
	pb := 1 + (w.b-1)*wbStrength
	gains := [3]float64{pb * w.soft, w.soft, pr * w.soft} // BGRX order
	for ch, g := range gains {
		bl := w.black[ch]
		scale := 255 / math.Max(255-bl, 64)
		for v := range 256 {
			lin := math.Max(0, float64(v)-bl) * scale
			l[ch][v] = gammaTab[min(int(lin*4*g), 1023)]
		}
	}
}

func (w *wb) update(s *stats) {
	k := 0.15 // smoothing
	// One black level for all channels (the sensor has one; per-channel tinted the shadows purple).
	bl := min(s.black[0], s.black[1], s.black[2])
	for ch := range 3 {
		w.black[ch] = w.black[ch]*(1-k) + bl*k
	}
	if s.mean[0] < 1 || s.mean[2] < 1 {
		return
	}
	w.r = clampf(w.r*(1-k)+(s.mean[1]/s.mean[2])*k, 0.5, 4)
	w.b = clampf(w.b*(1-k)+(s.mean[1]/s.mean[0])*k, 0.5, 4)
}

func parallelCopy(dst, src []byte) {
	const parts = 4
	var wg sync.WaitGroup
	n := len(dst)
	for i := range parts {
		wg.Add(1)
		go func(a, b int) {
			defer wg.Done()
			copy(dst[a:b], src[a:b])
		}(i*n/parts, (i+1)*n/parts)
	}
	wg.Wait()
}

// rotateInto copies the landscape camera frame (BGRX) into the portrait view, rotated,
// through the tables, boosts saturation, and samples histograms for AE/AWB/black level.
// Work is split by destination rows over 4 goroutines; each writes its rows sequentially.
func rotateInto(c *Canvas, view image.Rectangle, src []byte, stride, rot int, mirror bool, l *[3][256]byte) *stats {
	const workers = 4
	vh := view.Dy() // = camW
	var parts [workers]stats
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			rotateRows(c, view, src, stride, rot, mirror, l, w*vh/workers, (w+1)*vh/workers, &parts[w])
		}(w)
	}
	wg.Wait()
	c.Damage = append(c.Damage, view)
	t := &stats{}
	for i := range parts {
		for ch := range 3 {
			for v := range 256 {
				t.hist[ch][v] += parts[i].hist[ch][v]
			}
		}
		t.n += parts[i].n
	}
	t.finish()
	return t
}

// rotateRows fills destination rows [dy0, dy1). For destination (dx, dy):
// rot 90: source x = dy, y = camH-1-dx;  rot 270: source x = camW-1-dy, y = dx. Mirror flips dx first.
func rotateRows(c *Canvas, view image.Rectangle, src []byte, stride, rot int, mirror bool, l *[3][256]byte,
	dy0, dy1 int, p *stats) {
	dst, pitch := c.d.Shadow, c.d.Pitch
	vw := view.Dx() // = camH
	lb, lg, lr := &l[0], &l[1], &l[2]
	sat := int(math.Round(saturation * 256))
	for dy := dy0; dy < dy1; dy++ {
		sx := dy
		if rot != 90 {
			sx = camW - 1 - dy
		}
		out := dst[(view.Min.Y+dy)*pitch+view.Min.X*4:]
		sample := dy&3 == 0
		for dx := 0; dx < vw; dx++ {
			mx := dx
			if mirror {
				mx = vw - 1 - dx
			}
			sy := mx
			if rot == 90 {
				sy = camH - 1 - mx
			}
			i := sy*stride + sx*4
			b, g, r := src[i], src[i+1], src[i+2]
			if sample && dx&3 == 0 {
				p.hist[0][b]++
				p.hist[1][g]++
				p.hist[2][r]++
				p.n++
			}
			// tables, then saturation around luma: c' = l + (c - l) * sat
			B, G, R := int(lb[b]), int(lg[g]), int(lr[r])
			lum := (R*77 + G*150 + B*29) >> 8
			o := dx * 4
			out[o] = clamp8(lum + (B-lum)*sat>>8)
			out[o+1] = clamp8(lum + (G-lum)*sat>>8)
			out[o+2] = clamp8(lum + (R-lum)*sat>>8)
		}
	}
}

func clamp8(v int) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

func (a *ae) step(cam *Camera, mean float64) {
	if a.wait > 0 {
		a.wait--
		return
	}
	ratio := aeTarget / math.Max(mean*a.soft, 0.5)
	if ratio > 0.85 && ratio < 1.18 {
		return // close enough
	}
	ratio = math.Pow(clampf(ratio, 0.25, 4), 0.7) // damped
	order := []*ctrl{&a.exp, &a.again, &a.dgain}
	if ratio < 1 {
		order = []*ctrl{&a.dgain, &a.again, &a.exp}
	}
	if ratio < 1 && a.soft > 1 { // darker: drop software gain first
		a.soft = math.Max(1, a.soft*ratio)
		a.wait = 1
		return
	}
	moved := false
	for _, c := range order {
		if (ratio > 1 && c.v >= c.max) || (ratio < 1 && c.v <= c.min) {
			continue // this one is maxed out: use the next
		}
		nv := int32(float64(c.v)*ratio) + 1
		if ratio < 1 {
			nv = int32(float64(c.v) * ratio)
		}
		nv = max(c.min, min(c.max, nv))
		if ratio > 1 && c.v == 0 {
			nv = 32 // imx258 analogue gain starts at 0 (=1x): multiplying 0 goes nowhere
		}
		cam.SetCtrl(c.id, nv)
		c.v = nv
		moved = true
		break
	}
	if !moved && ratio > 1 { // sensor maxed out: brighten in software (more noise, like any high ISO)
		a.soft = math.Min(8, a.soft*ratio)
		a.wait = 1
		return
	}
	a.wait = 3 // sensor applies new values a couple of frames later
}

// savePNG writes what the viewfinder shows (the shadow buffer) as a PNG anyone can read.
func savePNG(d *Display, r image.Rectangle, name string) error {
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			i := (r.Min.Y+y)*d.Pitch + (r.Min.X+x)*4
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = d.Shadow[i+2], d.Shadow[i+1], d.Shadow[i], 255
		}
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func clampf(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
func ms(d time.Duration) float64       { return float64(d.Microseconds()) / 1000 }

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
