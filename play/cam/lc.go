package main

// lc mode: frames come from libcamera (via the lcgrab helper) already processed by the ISP
// hardware with libcamera's 3A and the sensor tuning file. We only convert NV12 -> BGRX,
// rotate, and show. Usage: sudo ./cam lc [front|rear]

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

type nv12 struct {
	w, h, stride int
	ts           time.Time // CLOCK_BOOTTIME
	data         []byte    // Y plane then interleaved UV plane; BGRX for live frames
	// live (livegrab) frames only
	bgrx   bool
	expUs  int
	gain   float64
	procUs int
}

func readLive(r io.Reader, out chan<- *nv12, free chan *nv12) error {
	return readLiveInfo(r, out, free, nil)
}

// readLiveInfo reads livegrab frames: 40-byte header then h*stride BGRX. The INFO record
// (mounting rotation, location) goes to info.
func readLiveInfo(r io.Reader, out chan<- *nv12, free chan *nv12, info func(rot, loc int)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	var hdr [40]byte
	le := binary.LittleEndian
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return err
		}
		if le.Uint32(hdr[0:]) == 0x4f464e49 { // INFO
			if info != nil {
				info(int(le.Uint32(hdr[4:])), int(le.Uint32(hdr[8:])))
			}
			continue
		}
		if le.Uint32(hdr[0:]) != 0x4556494c {
			return fmt.Errorf("livegrab: bad frame header")
		}
		w, h, st := int(le.Uint32(hdr[4:])), int(le.Uint32(hdr[8:])), int(le.Uint32(hdr[12:]))
		var f *nv12
		select {
		case f = <-free:
		default:
			f = &nv12{}
		}
		n := st * h
		if cap(f.data) < n {
			f.data = make([]byte, n)
		}
		f.w, f.h, f.stride, f.data, f.bgrx = w, h, st, f.data[:n], true
		f.ts = time.Unix(0, int64(le.Uint64(hdr[16:])))
		f.expUs, f.gain, f.procUs = int(le.Uint32(hdr[24:])), float64(le.Uint32(hdr[28:]))/1000, int(le.Uint32(hdr[32:]))
		if _, err := io.ReadFull(br, f.data); err != nil {
			return err
		}
		select {
		case out <- f:
		default:
			free <- f
		}
	}
}

// Full-range BT.601 (libcamera reports sYCC) lookup tables.
var yuvRV, yuvGU, yuvGV, yuvBU [256]int
var yLUT [256]byte

// setupLUTs builds the YUV->RGB tables. On top of libcamera's image: lift < 1 brightens
// shadows (Y' = Y^lift; libcamera keeps exposure short to protect highlights), sat > 1
// adds colour back (the lift makes everything look grey).
func setupLUTs(lift, sat float64) {
	for i := range 256 {
		yLUT[i] = byte(math.Round(255 * math.Pow(float64(i)/255, lift)))
		c := float64(i-128) * sat
		yuvRV[i] = int(1.402 * c)
		yuvGU[i] = int(-0.344136 * c)
		yuvGV[i] = int(-0.714136 * c)
		yuvBU[i] = int(1.772 * c)
	}
}

func readFrames(r io.Reader, out chan<- *nv12, free chan *nv12) error {
	return readLC(r, out, free, nil, nil)
}

// readLC reads lcgrab records: viewfinder frames go to out (dropped if the display is behind),
// full-resolution stills to stills, and the INFO record (mounting rotation, location) to info.
func readLC(r io.Reader, out chan<- *nv12, free chan *nv12, stills chan<- *nv12, info func(rot, loc int)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	var hdr [24]byte
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return err
		}
		le := binary.LittleEndian
		magic := le.Uint32(hdr[0:])
		w, h, st := int(le.Uint32(hdr[4:])), int(le.Uint32(hdr[8:])), int(le.Uint32(hdr[12:]))
		ns := int64(le.Uint64(hdr[16:]))
		switch magic {
		case 0x4f464e49: // INFO
			if info != nil {
				info(w, h)
			}
			continue
		case 0x4c495453: // STIL
			f := &nv12{w: w, h: h, stride: st, ts: time.Unix(0, ns), data: make([]byte, st*h*3/2)}
			if _, err := io.ReadFull(br, f.data); err != nil {
				return err
			}
			if stills != nil {
				stills <- f
			}
			continue
		case 0x5247434c: // LCGR
		default:
			return fmt.Errorf("lcgrab: bad frame header")
		}
		var f *nv12
		select {
		case f = <-free:
		default:
			f = &nv12{}
		}
		n := st * h * 3 / 2
		if cap(f.data) < n {
			f.data = make([]byte, n)
		}
		f.w, f.h, f.stride, f.data = w, h, st, f.data[:n]
		f.ts = time.Unix(0, ns)
		if _, err := io.ReadFull(br, f.data); err != nil {
			return err
		}
		select {
		case out <- f:
		default: // display is behind: drop this frame
			free <- f
		}
	}
}

func runLC(d *Display, which string, live bool) {
	cfg := cameras[which]
	idx := map[string]string{"front": "1", "rear": "2"}[which]
	// optional tuning: sudo EV=2 MAXMS=150 LIFT=0.6 SAT=1.2 ./cam lc
	ev, maxms := os.Getenv("EV"), os.Getenv("MAXMS")
	if ev == "" {
		ev = "1"
	}
	if maxms == "" {
		maxms = "100"
	}
	lift, sat := envF("LIFT", 0.7), envF("SAT", 1.2)
	setupLUTs(lift, sat)
	fmt.Printf("lift %.2f  sat %.2f  ev %s  max frame %s ms\n", lift, sat, ev, maxms)

	// live view: lcgrab streams NV12; it owns the camera, so it is stopped while taking a photo
	var cmd *exec.Cmd
	var frames chan *nv12
	free := make(chan *nv12, 4)
	startLive := func() {
		if live {
			cmd = exec.Command("./livegrab", idx, fmt.Sprint(camW), fmt.Sprint(camH))
		} else {
			cmd = exec.Command("./lcgrab", idx, fmt.Sprint(camW), fmt.Sprint(camH), ev, maxms)
		}
		cmd.Stderr = os.Stderr
		pipe, err := cmd.StdoutPipe()
		must(err)
		must(cmd.Start())
		frames = make(chan *nv12, 1)
		ch := frames
		go func() {
			read := readFrames
			if live {
				read = readLive
			}
			if err := read(pipe, ch, free); err != nil && err != io.EOF {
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
		for range frames { // until the reader goroutine is done
		}
		cmd, frames = nil, nil
	}

	c := &Canvas{d: d}
	small := NewFont(26)
	view := image.Rect(0, 0, d.W, d.W*camW/camH)
	bar := image.Rect(0, view.Max.Y, d.W, d.H)
	c.Fill(c.Bounds(), barBg)
	c.Damage = nil
	must(d.Show())

	flips := make(chan time.Time, 4)
	go d.ReadFlips(flips)
	taps := tapChan(d)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	bootOff := bootNow().Sub(monoNow())
	var (
		flipping       bool
		inflightTS     time.Time
		lastLat, convT time.Duration
		shown, photos  int
		fps            float64
		fpsN           int
		fpsT0          = time.Now()
		pending        *nv12
		lastExp        = 33000
		lastGain       = 1.0
		procMs         float64
		photoDone      chan photoResult // non-nil while a photo is being taken
		showingPhoto   bool
	)
	quit := func() {
		stopLive()
		d.Restore()
		fmt.Printf("\nshown %d frames\n", shown)
		os.Exit(0)
	}
	// present draws the bar lines and flips (waiting for the previous flip first)
	present := func(lines ...string) {
		if flipping {
			<-flips
			flipping = false
		}
		c.Fill(bar, barBg)
		for i, l := range lines {
			c.Text(small, 16, bar.Min.Y+40+40*i, barFg, barBg, l)
		}
		must(d.Flip(c.Damage))
		c.Damage = c.Damage[:0]
		flipping = true
	}
	startLive()
	for {
		var fr chan *nv12 = frames
		select {
		case <-sig:
			quit()
		case <-taps:
			switch {
			case photoDone != nil: // busy developing: ignore
			case showingPhoto: // back to live view
				showingPhoto = false
				startLive()
			default: // take a photo
				stopLive()
				if pending != nil {
					free <- pending
					pending = nil
				}
				photos++
				present("taking photo...", "raw 33 ms -> develop on the CPU")
				photoDone = make(chan photoResult, 1)
				exp, gain := 33000, 1.0
				if live { // same exposure as the live view
					exp, gain = lastExp, lastGain
				}
				go func(n int, out chan photoResult) { out <- takePhoto(n, exp, gain) }(photos, photoDone)
			}
		case r := <-photoDone:
			photoDone = nil
			showingPhoto = true
			if r.err != nil {
				fmt.Println("photo:", r.err)
				present("photo failed:", r.err.Error(), "tap = back to live")
				break
			}
			fmt.Printf("saved %s  (capture %.1f s, develop %.1f s)\n", r.path, r.capT.Seconds(), r.devT.Seconds())
			if flipping {
				<-flips
				flipping = false
			}
			showPhoto(c, view, r.img)
			present("photo: "+r.path, fmt.Sprintf("capture %.1f s  develop %.1f s", r.capT.Seconds(), r.devT.Seconds()),
				"(not mirrored: as others see you)", "tap = back to live")
		case at := <-flips:
			flipping = false
			lastLat = at.Add(bootOff).Sub(inflightTS)
		case f, ok := <-fr:
			if !ok {
				if cmd != nil { // lcgrab died on its own
					quit()
				}
				break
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
		t0 := monoNow()
		if f.bgrx {
			bgrxInto(c, view, f, cfg.Rotate, cfg.Mirror)
			lastExp, lastGain, procMs = f.expUs, f.gain, float64(f.procUs)/1000
		} else {
			nv12Into(c, view, f, cfg.Rotate, cfg.Mirror)
		}
		convT = monoNow().Sub(t0)
		inflightTS = f.ts
		free <- f

		fpsN++
		if dt := time.Since(fpsT0); dt >= time.Second {
			fps = float64(fpsN) / dt.Seconds()
			fmt.Printf("%.1f fps  convert+rotate %.1f ms  frame->screen %.0f ms\n", fps, ms(convT), ms(lastLat))
			fpsN, fpsT0 = 0, time.Now()
		}
		if live {
			present(fmt.Sprintf("live recipe %s  %.1f fps  frame->screen %.0f ms", which, fps, ms(lastLat)),
				fmt.Sprintf("cpu: recipe %.0f ms  rotate %.1f ms", procMs, ms(convT)),
				fmt.Sprintf("exposure %.1f ms  gain %.2f", float64(lastExp)/1000, lastGain),
				"tap = take photo (8 MP, same exposure)")
		} else {
			present(fmt.Sprintf("libcamera %s  %.1f fps  frame->screen %.0f ms", which, fps, ms(lastLat)),
				fmt.Sprintf("cpu: convert+rotate %.1f ms", ms(convT)),
				"live: ISP + libcamera 3A",
				"tap = take photo (raw + our recipe)")
		}
		shown++
	}
}

// nv12Into converts + rotates into the portrait view, split over 4 goroutines by destination rows.
func nv12Into(c *Canvas, view image.Rectangle, f *nv12, rot int, mirror bool) {
	const workers = 4
	vh := view.Dy()
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(dy0, dy1 int) {
			defer wg.Done()
			nv12Rows(c, view, f, rot, mirror, dy0, dy1)
		}(w*vh/workers, (w+1)*vh/workers)
	}
	wg.Wait()
	c.Damage = append(c.Damage, view)
}

func nv12Rows(c *Canvas, view image.Rectangle, f *nv12, rot int, mirror bool, dy0, dy1 int) {
	dst, pitch := c.d.Shadow, c.d.Pitch
	vw := view.Dx()
	Y := f.data[:f.stride*f.h]
	UV := f.data[f.stride*f.h:]
	for dy := dy0; dy < dy1; dy++ {
		sx := dy
		if rot != 90 {
			sx = f.w - 1 - dy
		}
		out := dst[(view.Min.Y+dy)*pitch+view.Min.X*4:]
		for dx := 0; dx < vw; dx++ {
			mx := dx
			if mirror {
				mx = vw - 1 - dx
			}
			sy := mx
			if rot == 90 {
				sy = f.h - 1 - mx
			}
			y := int(yLUT[Y[sy*f.stride+sx]])
			ui := (sy/2)*f.stride + sx&^1
			u, v := UV[ui], UV[ui+1]
			o := dx * 4
			out[o] = clamp8(y + yuvBU[u])
			out[o+1] = clamp8(y + yuvGU[u] + yuvGV[v])
			out[o+2] = clamp8(y + yuvRV[v])
		}
	}
}

// bgrxInto rotates a BGRX frame into the portrait view (same mapping as nv12Rows), 4 goroutines.
func bgrxInto(c *Canvas, view image.Rectangle, f *nv12, rot int, mirror bool) {
	const workers = 4
	vh, vw := view.Dy(), view.Dx()
	dst, pitch := c.d.Shadow, c.d.Pitch
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(dy0, dy1 int) {
			defer wg.Done()
			for dy := dy0; dy < dy1; dy++ {
				sx := dy
				if rot != 90 {
					sx = f.w - 1 - dy
				}
				out := dst[(view.Min.Y+dy)*pitch+view.Min.X*4:]
				for dx := 0; dx < vw; dx++ {
					mx := dx
					if mirror {
						mx = vw - 1 - dx
					}
					sy := mx
					if rot == 90 {
						sy = f.h - 1 - mx
					}
					si := sy*f.stride + sx*4
					copy(out[dx*4:dx*4+4], f.data[si:si+4])
				}
			}
		}(w*vh/workers, (w+1)*vh/workers)
	}
	wg.Wait()
	c.Damage = append(c.Damage, view)
}

// tapChan delivers one event per finger lift (if the touchscreen opens).
func tapChan(d *Display) chan struct{} {
	taps := make(chan struct{}, 1)
	td, err := OpenTouch(d.W, d.H)
	if err != nil {
		return taps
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
					case taps <- struct{}{}:
					default:
					}
				}
			}
		}
	}()
	return taps
}

func envF(name string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(name), 64); err == nil {
		return v
	}
	return def
}
