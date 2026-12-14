// typer: throwaway experiment. Top half shows what you type, bottom half is a keyboard.
// Draws straight to the panel (DRM dumb buffer) and reads the touchscreen (evdev). Run as root.
package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

var (
	textBg   = color.RGBA{250, 250, 245, 255}
	textFg   = color.RGBA{20, 20, 20, 255}
	statusBg = color.RGBA{45, 45, 50, 255}
	statusFg = color.RGBA{170, 220, 170, 255}
)

// sample: one input event waiting to be seen on screen.
type sample struct {
	label string
	typed bool // false = key lit (finger down), true = character typed (finger up)
	when  time.Time
	drawn time.Time // when our drawing for it finished (CPU side)
}

type app struct {
	c        *Canvas
	kb       *Keyboard
	textArea image.Rectangle
	status   image.Rectangle
	lines    [][]rune // wrapped lines; the last one has the cursor
	top      int      // first visible line
	face     *Font
	small    *Font
	pressed  map[int]*Key // slot -> key under that finger

	// hold-to-repeat (characters, Del, Enter)
	repeatT    *time.Timer
	repeatSlot int
	repeated   bool // the held key already fired, so lifting must not fire again

	pending  []sample // drawn into the shadow, not yet flipped
	inflight []sample // in the flip that is waiting for vblank
	flipping bool
	frames   int

	lastLit, lastTyped time.Duration
	n                  int
	sumTyped, maxTyped time.Duration
}

func main() {
	d, err := OpenDisplay()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	td, err := OpenTouch(d.W, d.H)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	a := &app{c: &Canvas{d: d}, face: NewFont(44), small: NewFont(24), lines: [][]rune{nil}, pressed: map[int]*Key{}}
	half := d.H / 2
	a.textArea = image.Rect(0, 0, d.W, half)
	a.status = image.Rect(0, half, d.W, half+40)
	a.kb = NewKeyboard(image.Rect(0, half+40, d.W, d.H))

	a.c.Fill(a.textArea, textBg)
	a.redrawRows(0, a.fit())
	a.drawStatus()
	a.kb.Draw(a.c)
	a.c.Damage = nil
	if err := d.Show(); err != nil {
		fmt.Fprintln(os.Stderr, "SETCRTC:", err, "(need root / someone else owns the screen?)")
		os.Exit(1)
	}
	fmt.Println("running (double-buffered, vsync); Ctrl-C to quit")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	touches := make(chan []Touch)
	go func() {
		for {
			ts, err := td.Read()
			if err != nil {
				fmt.Fprintln(os.Stderr, "touch:", err)
				close(touches)
				return
			}
			touches <- ts
		}
	}()
	flips := make(chan time.Time, 4)
	go d.ReadFlips(flips)
	a.repeatT = time.NewTimer(time.Hour)
	a.repeatT.Stop()

	for {
		select {
		case <-sig:
			d.Restore()
			fmt.Printf("\ntyped: %q\nkeys: %d, lift->on screen avg %.1f ms max %.1f ms, frames %d\n",
				a.typed(), a.n, ms(a.avg()), ms(a.maxTyped), a.frames)
			return
		case ts, ok := <-touches:
			if !ok {
				d.Restore()
				return
			}
			for _, t := range ts {
				a.handle(t)
			}
		case <-a.repeatT.C:
			if k := a.pressed[a.repeatSlot]; repeatable(k) {
				a.press(k)
				a.kb.DrawKey(a.c, k, true) // still held: keep it lit
				a.repeated = true
				a.repeatT.Reset(repeatEvery)
			}
		case at := <-flips:
			a.flipping = false
			a.frames++
			a.measure(at)
		}
		// Only one flip in flight; changes made meanwhile wait for the next vblank.
		if !a.flipping && len(a.c.Damage) > 0 {
			if err := d.Flip(a.c.Damage); err != nil {
				fmt.Fprintln(os.Stderr, err)
				d.Restore()
				os.Exit(1)
			}
			a.c.Damage = a.c.Damage[:0]
			a.inflight, a.pending = a.pending, nil
			a.flipping = true
		}
	}
}

func (a *app) measure(onScreen time.Time) {
	if len(a.inflight) == 0 {
		return
	}
	for _, s := range a.inflight {
		lat := onScreen.Sub(s.when)
		if !s.typed {
			a.lastLit = lat
			continue
		}
		a.lastTyped = lat
		a.n++
		a.sumTyped += lat
		a.maxTyped = max(a.maxTyped, lat)
		fmt.Printf("%-7q lift->drawn %5.1f ms  lift->on screen %5.1f ms\n", s.label, ms(s.drawn.Sub(s.when)), ms(lat))
	}
	a.inflight = nil
	a.drawStatus()
}

func (a *app) avg() time.Duration {
	if a.n == 0 {
		return 0
	}
	return a.sumTyped / time.Duration(a.n)
}

func repeatable(k *Key) bool {
	return k != nil && (k.Kind == kChar || k.Kind == kDel || k.Kind == kEnter)
}

const (
	repeatDelay = 400 * time.Millisecond
	repeatEvery = 50 * time.Millisecond
)

func (a *app) handle(t Touch) {
	prev := a.pressed[t.Slot]
	if t.Down {
		k := a.kb.At(t.X, t.Y)
		if k != prev {
			if prev != nil {
				a.kb.DrawKey(a.c, prev, false)
			}
			if k != nil {
				a.kb.DrawKey(a.c, k, true)
			}
			a.pressed[t.Slot] = k
			if t.Slot == a.repeatSlot {
				a.repeatT.Stop() // finger slid off the key: no repeat
				a.repeated = false
			}
			if repeatable(k) {
				a.repeatSlot, a.repeated = t.Slot, false
				a.repeatT.Reset(repeatDelay)
			}
			if prev == nil && k != nil {
				a.pending = append(a.pending, sample{label: k.Label, when: t.When, drawn: monoNow()})
			}
		}
		return
	}
	// finger lifted: type the key it was on (unless hold-to-repeat already did)
	delete(a.pressed, t.Slot)
	if prev == nil {
		return
	}
	if t.Slot == a.repeatSlot {
		a.repeatT.Stop()
		if a.repeated {
			a.repeated = false
			a.kb.DrawKey(a.c, prev, false)
			return
		}
	}
	a.press(prev)
	a.pending = append(a.pending, sample{label: prev.Label, typed: true, when: t.When, drawn: monoNow()})
}

func (a *app) press(k *Key) {
	switch k.Kind {
	case kChar:
		s := k.Out
		if a.kb.Shift {
			s = toUpper(s)
			a.kb.Shift = false
			a.kb.Draw(a.c)
		} else {
			a.kb.DrawKey(a.c, k, false)
		}
		for _, r := range s {
			a.insert(r)
		}
	case kDel:
		a.backspace()
		a.kb.DrawKey(a.c, k, false)
	case kEnter:
		a.insert('\n')
		a.kb.DrawKey(a.c, k, false)
	case kShift:
		a.kb.Shift = !a.kb.Shift
		a.kb.Draw(a.c)
	case kLayer:
		if a.kb.Layer == "abc" {
			a.kb.Layer = "123"
		} else {
			a.kb.Layer = "abc"
		}
		a.kb.Shift = false
		a.kb.layout()
		a.kb.Draw(a.c)
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (a *app) drawStatus() {
	a.c.Fill(a.status, statusBg)
	s := fmt.Sprintf("on screen: lit %.1f ms  typed %.1f ms  avg %.1f  max %.1f",
		ms(a.lastLit), ms(a.lastTyped), ms(a.avg()), ms(a.maxTyped))
	a.c.Text(a.small, 12, a.status.Min.Y+28, statusFg, statusBg, s)
}

// Text model: lines are wrapped as you type, so each key touches at most two lines.
// Drawing cost depends on line length and screen size, never on how much text exists.

const margin = 24

func (a *app) lineH() int { return a.face.Height() + 8 }
func (a *app) fit() int   { return (a.textArea.Dy() - 2*margin) / a.lineH() }

func (a *app) typed() string {
	var b strings.Builder
	for i, l := range a.lines {
		if i > 0 {
			b.WriteByte('\n') // note: soft wraps also show as newlines here
		}
		b.WriteString(string(l))
	}
	return b.String()
}

func (a *app) insert(r rune) {
	before := len(a.lines) - 1
	last := &a.lines[len(a.lines)-1]
	switch {
	case r == '\n':
		a.lines = append(a.lines, nil)
	case a.width(*last)+a.face.Adv(r) > a.textArea.Dx()-2*margin:
		a.lines = append(a.lines, []rune{r})
	default:
		*last = append(*last, r)
	}
	a.changed(before)
}

func (a *app) backspace() {
	last := len(a.lines) - 1
	switch {
	case len(a.lines[last]) > 0:
		a.lines[last] = a.lines[last][:len(a.lines[last])-1]
	case last > 0:
		a.lines = a.lines[:last]
	default:
		return
	}
	a.changed(len(a.lines) - 1)
}

func (a *app) width(l []rune) int {
	w := 0
	for _, r := range l {
		w += a.face.Adv(r)
	}
	return w
}

// changed redraws the rows from line `from` to the end: usually one or two rows;
// all visible rows only when the view scrolls.
func (a *app) changed(from int) {
	top := max(0, len(a.lines)-a.fit())
	if top != a.top {
		a.top = top
		a.redrawRows(0, a.fit())
		return
	}
	a.redrawRows(from-a.top, min(a.fit(), from-a.top+2)) // +1 row: a line removed by backspace
}

// redrawRows repaints screen rows [r0, r1): background, text, and the cursor on the last line.
func (a *app) redrawRows(r0, r1 int) {
	r0 = max(r0, 0)
	lh := a.lineH()
	for row := r0; row < r1; row++ {
		y := a.textArea.Min.Y + margin + row*lh
		a.c.Fill(image.Rect(0, y, a.textArea.Dx(), y+lh), textBg)
		i := a.top + row
		if i >= len(a.lines) {
			continue
		}
		x := a.c.Text(a.face, margin, y+a.face.Ascent, textFg, textBg, string(a.lines[i]))
		if i == len(a.lines)-1 {
			a.c.Fill(image.Rect(x+2, y, x+5, y+lh-8), color.RGBA{60, 120, 220, 255})
		}
	}
}
