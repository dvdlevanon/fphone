package main

// Mini camera app (throwaway, for testing). Image processing = the recipe David picked blind (#42),
// on the CPU from raw frames: live view (livegrab) and photos (rawgrab + develop). Generic: all
// sensor data (black level, lens shading, colour matrix) comes from the per-sensor libcamera tuning
// files in ./tuning; rotation and facing from libcamera's camera properties. No sensor in this code.
// Buttons: shutter, flash (off / torch / flash), front/rear switch; after each shot the photo with
// an X button that discards it. Usage: sudo ./cam app     TUNING=<dir> to use other tuning files.

import (
	"fmt"
	"image"
	"image/color"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const torchPath = "/sys/class/leds/white:flash/brightness"

func setTorch(on bool) {
	v := "0"
	if on {
		v = "1"
	}
	if err := os.WriteFile(torchPath, []byte(v), 0); err != nil {
		fmt.Println("torch:", err)
	}
}

// posChan delivers the position of every finger lift.
func posChan(d *Display) chan image.Point {
	ch := make(chan image.Point, 4)
	td, err := OpenTouch(d.W, d.H)
	if err != nil {
		fmt.Println("touch:", err)
		return ch
	}
	go func() {
		for {
			ts, err := td.Read()
			if err != nil {
				return
			}
			for _, t := range ts {
				if !t.Down {
					select {
					case ch <- image.Pt(t.X, t.Y):
					default:
					}
				}
			}
		}
	}()
	return ch
}

// disc fills a circle (ring if inner > 0) straight into the shadow buffer.
func disc(c *Canvas, cx, cy, r, inner int, col color.RGBA) {
	dst, pitch := c.d.Shadow, c.d.Pitch
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			d2 := x*x + y*y
			if d2 > r*r || d2 < inner*inner {
				continue
			}
			px, py := cx+x, cy+y
			if px < 0 || py < 0 || px >= c.d.W || py >= c.d.H {
				continue
			}
			o := py*pitch + px*4
			dst[o], dst[o+1], dst[o+2] = col.B, col.G, col.R
		}
	}
	c.Damage = append(c.Damage, image.Rect(cx-r, cy-r, cx+r+1, cy+r+1).Intersect(c.Bounds()))
}

func near(p image.Point, cx, cy, r int) bool {
	dx, dy := p.X-cx, p.Y-cy
	return dx*dx+dy*dy <= r*r
}

func runApp(d *Display, which string) {
	tuning := os.Getenv("TUNING")
	if tuning == "" {
		exe, err := os.Executable()
		must(err)
		tuning = filepath.Join(filepath.Dir(exe), "tuning")
	}
	// inherited by the helpers (livegrab, rawgrab, develop): where the sensor tuning files are
	os.Setenv("LIBCAMERA_IPA_CONFIG_PATH", tuning)
	os.Setenv("LIBCAMERA_LOG_LEVELS", "*:ERROR")
	camIdx := func() string { return map[string]string{"front": "1", "rear": "2"}[which] }

	var (
		cmd    *exec.Cmd
		frames chan *nv12
		infos  = make(chan [2]int, 1)
		rot    = 270  // clockwise turn for the portrait screen; set from libcamera's INFO record
		mirror = true // front camera preview is mirrored
	)
	free := make(chan *nv12, 4)
	startLive := func() {
		cmd = exec.Command("./livegrab", camIdx(), fmt.Sprint(camW), fmt.Sprint(camH))
		cmd.Stderr = os.Stderr
		pipe, err := cmd.StdoutPipe()
		must(err)
		must(cmd.Start())
		frames = make(chan *nv12, 1)
		ch := frames
		go func() {
			err := readLiveInfo(pipe, ch, free, func(r, loc int) { infos <- [2]int{r, loc} })
			if err != nil && err != io.EOF {
				fmt.Fprintln(os.Stderr, "frames:", err)
			}
			close(ch)
		}()
	}
	stopLive := func() {
		if cmd == nil {
			return
		}
		cmd.Process.Kill()
		cmd.Wait()
		for range frames {
		}
		cmd, frames = nil, nil
	}

	c := &Canvas{d: d}
	small, big := NewFont(26), NewFont(40)
	view := image.Rect(0, 0, d.W, d.W*camW/camH)
	bar := image.Rect(0, view.Max.Y, d.W, d.H)
	white := color.RGBA{255, 255, 255, 255}
	grey := color.RGBA{90, 90, 90, 255}
	dark := color.RGBA{30, 30, 30, 255}
	yellow := color.RGBA{255, 210, 0, 255}

	// layout (bottom area)
	shX, shY, shR := d.W/2, bar.Min.Y+(bar.Dy())/2+20, 90 // shutter
	flX, flY, flR := 120, shY, 60                         // flash button
	swX, swY, swR := d.W-120, shY, 60                     // front/rear switch
	xX, xY, xR := view.Max.X-70, view.Min.Y+70, 45        // X on the photo
	statusY := bar.Min.Y + 45

	flashModes := []string{"off", "torch", "flash"}
	flash := 0
	const (
		live     = iota
		metering // flash mode: torch on, letting libcamera's auto exposure settle before the shot
		busy     // photo being taken / developed
		photo
	)
	mode := live

	var (
		flipping             bool
		pending              *nv12
		fps, procMs          float64
		lastExp              = 33000
		lastGain             = 1.0
		fpsN                 int
		fpsT0                = time.Now()
		photos               int
		photoPath            string
		photoDone            chan photoResult
		meterUntil           time.Time
		shotAt               time.Time
		status               string
		statusDirty, uiDirty = true, true
	)
	flips := make(chan time.Time, 4)
	go d.ReadFlips(flips)
	taps := posChan(d)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	tick := time.NewTicker(250 * time.Millisecond)

	drawUI := func() {
		c.Fill(bar, barBg)
		if mode == photo {
			c.Text(small, 24, bar.Min.Y+120, barFg, barBg, "tap X to discard")
		} else {
			disc(c, shX, shY, shR, shR-10, white) // shutter ring
			inner := white
			if mode != live {
				inner = grey
			}
			disc(c, shX, shY, shR-18, 0, inner)
			fcol := grey
			if flash > 0 {
				fcol = yellow
			}
			disc(c, flX, flY, flR, 0, fcol)
			label := flashModes[flash]
			c.Text(small, flX-small.Width(label)/2, flY+10, dark, fcol, label)
			c.Text(small, flX-small.Width("flash")/2, flY+flR+40, barFg, barBg, "flash")
			disc(c, swX, swY, swR, 0, grey)
			c.Text(small, swX-small.Width(which)/2, swY+10, white, grey, which)
			c.Text(small, swX-small.Width("camera")/2, swY+swR+40, barFg, barBg, "camera")
		}
		statusDirty = true
		uiDirty = false
	}
	drawStatus := func() {
		c.Fill(image.Rect(0, bar.Min.Y, d.W, statusY+20), barBg)
		c.Text(small, 24, statusY, barFg, barBg, status)
		statusDirty = false
	}
	flip := func() {
		if flipping {
			<-flips
			flipping = false
		}
		if uiDirty {
			drawUI()
		}
		if statusDirty {
			drawStatus()
		}
		must(d.Flip(c.Damage))
		c.Damage = c.Damage[:0]
		flipping = true
	}
	quit := func() {
		stopLive()
		setTorch(false)
		d.Restore()
		os.Exit(0)
	}
	setFlash := func(f int) {
		flash = f
		setTorch(flash == 1)
		uiDirty = true
	}
	shoot := func() {
		stopLive()
		if pending != nil {
			free <- pending
			pending = nil
		}
		mode = busy
		photos++
		shotAt = time.Now()
		status = "taking photo..."
		uiDirty = true
		flip()
		exp, gain, useFlash, idx, r := lastExp, lastGain, flash == 2, camIdx(), rot
		photoDone = make(chan photoResult, 1)
		go func(n int, out chan photoResult) {
			out <- takePhotoThen(n, idx, r, exp, gain, func() {
				if useFlash {
					setTorch(false)
				}
			})
		}(photos, photoDone)
	}

	c.Fill(c.Bounds(), barBg)
	c.Damage = nil
	must(d.Show())
	setTorch(false)
	startLive()
	for {
		var fr chan *nv12 = frames
		select {
		case <-sig:
			quit()
		case in := <-infos:
			rot, mirror = (360-in[0])%360, in[1] == 0
			fmt.Printf("%s camera: libcamera rotation %d, location %d -> turn %d clockwise, mirror %v\n",
				which, in[0], in[1], rot, mirror)
			continue
		case <-tick.C:
			if mode == metering && time.Now().After(meterUntil) {
				shoot()
			}
			continue
		case p := <-taps:
			switch mode {
			case live:
				if near(p, shX, shY, shR+20) {
					if flash == 2 {
						setTorch(true)
						mode = metering
						meterUntil = time.Now().Add(1200 * time.Millisecond)
						status = "flash: metering..."
						statusDirty, uiDirty = true, true
					} else {
						shoot()
					}
				} else if near(p, flX, flY, flR+20) {
					setFlash((flash + 1) % len(flashModes))
				} else if near(p, swX, swY, swR+20) {
					stopLive()
					if pending != nil {
						free <- pending
						pending = nil
					}
					which = map[string]string{"front": "rear", "rear": "front"}[which]
					uiDirty = true
					startLive()
				}
			case photo:
				if near(p, xX, xY, xR+25) {
					os.Remove(photoPath)
					fmt.Println("discarded", photoPath)
					mode = live
					status = ""
					uiDirty = true
					setTorch(flash == 1)
					startLive()
				}
			}
			if pending == nil && !flipping && (uiDirty || statusDirty) {
				flip()
			}
			continue
		case r := <-photoDone:
			photoDone = nil
			mode = photo
			uiDirty = true
			if flipping {
				<-flips
				flipping = false
			}
			if pending != nil {
				free <- pending
				pending = nil
			}
			if r.err != nil {
				fmt.Println("photo:", r.err)
				status = "photo failed: " + r.err.Error()
				c.Fill(view, dark)
				photoPath = ""
			} else {
				photoPath = r.path
				status = fmt.Sprintf("capture %.1fs  develop %.1fs", r.capT.Seconds(), r.devT.Seconds())
				fmt.Printf("saved %s (%s camera; shutter to shown %.1fs)\n", r.path, which, time.Since(shotAt).Seconds())
				showPhoto(c, view, r.img)
			}
			disc(c, xX, xY, xR, 0, dark)
			disc(c, xX, xY, xR, xR-4, white)
			c.Text(big, xX-big.Width("X")/2, xY+14, white, dark, "X")
			flip()
			continue
		case <-flips:
			flipping = false
		case f, ok := <-fr:
			if !ok {
				if cmd != nil {
					quit()
				}
				continue
			}
			if pending != nil {
				free <- pending
			}
			pending = f
		}
		if flipping || pending == nil || frames == nil {
			continue
		}
		f := pending
		pending = nil
		bgrxInto(c, view, f, rot, mirror)
		lastExp, lastGain, procMs = f.expUs, f.gain, float64(f.procUs)/1000
		free <- f
		fpsN++
		if dt := time.Since(fpsT0); dt >= time.Second {
			fps = float64(fpsN) / dt.Seconds()
			fpsN, fpsT0 = 0, time.Now()
			if mode == live {
				status = fmt.Sprintf("%.0f fps  exp %.0f ms  gain %.1f  cpu %.0f ms", fps, float64(lastExp)/1000, lastGain, procMs)
				statusDirty = true
			}
		}
		flip()
	}
}
