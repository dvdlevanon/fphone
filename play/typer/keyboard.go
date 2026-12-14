package main

import (
	"image"
	"image/color"
)

type keyKind int

const (
	kChar keyKind = iota
	kShift
	kDel
	kEnter
	kLayer // switch letters <-> symbols
)

type Key struct {
	Label string
	Out   string
	Kind  keyKind
	R     image.Rectangle
}

// row spec: label + width in units (screen width = 10 units). "" label = empty gap.
type spec struct {
	label string
	w     float64
	kind  keyKind
}

func chars(s string) []spec {
	var out []spec
	for _, r := range s {
		out = append(out, spec{string(r), 1, kChar})
	}
	return out
}

func gap(w float64) spec { return spec{"", w, kChar} }

func cat(parts ...[]spec) []spec {
	var out []spec
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

var layouts = map[string][][]spec{
	"abc": {
		chars("qwertyuiop"),
		cat([]spec{gap(0.5)}, chars("asdfghjkl"), []spec{gap(0.5)}),
		cat([]spec{{"Shift", 1.5, kShift}}, chars("zxcvbnm"), []spec{{"Del", 1.5, kDel}}),
		{{"123", 1.5, kLayer}, {",", 1, kChar}, {" ", 5, kChar}, {".", 1, kChar}, {"Enter", 1.5, kEnter}},
	},
	"123": {
		chars("1234567890"),
		chars("@#$_&-+()/"),
		cat([]spec{{"=", 1.5, kChar}}, chars("*\"':;!?"), []spec{{"Del", 1.5, kDel}}),
		{{"ABC", 1.5, kLayer}, {",", 1, kChar}, {" ", 5, kChar}, {".", 1, kChar}, {"Enter", 1.5, kEnter}},
	},
}

type Keyboard struct {
	Area  image.Rectangle
	Keys  []Key
	Layer string
	Shift bool
	face  *Font
	small *Font
}

func NewKeyboard(area image.Rectangle) *Keyboard {
	kb := &Keyboard{Area: area, Layer: "abc", face: NewFont(40), small: NewFont(28)}
	kb.layout()
	return kb
}

func (kb *Keyboard) layout() {
	kb.Keys = kb.Keys[:0]
	rows := layouts[kb.Layer]
	unit := float64(kb.Area.Dx()) / 10
	rowH := kb.Area.Dy() / len(rows)
	for ri, row := range rows {
		y0 := kb.Area.Min.Y + ri*rowH
		x := float64(kb.Area.Min.X)
		for _, s := range row {
			x1 := x + s.w*unit
			if s.label != "" {
				out := s.label
				if s.kind != kChar {
					out = ""
				}
				kb.Keys = append(kb.Keys, Key{Label: s.label, Out: out, Kind: s.kind,
					R: image.Rect(int(x), y0, int(x1), y0+rowH)})
			}
			x = x1
		}
	}
}

// At returns the key under (x, y), or nil.
func (kb *Keyboard) At(x, y int) *Key {
	p := image.Pt(x, y)
	for i := range kb.Keys {
		if p.In(kb.Keys[i].R) {
			return &kb.Keys[i]
		}
	}
	return nil
}

var (
	kbBg     = color.RGBA{30, 30, 34, 255}
	keyBg    = color.RGBA{70, 70, 78, 255}
	keySpec  = color.RGBA{50, 50, 58, 255}
	keyPress = color.RGBA{60, 120, 220, 255}
	keyText  = color.RGBA{235, 235, 235, 255}
)

func (kb *Keyboard) Draw(c *Canvas) {
	c.Fill(kb.Area, kbBg)
	for i := range kb.Keys {
		kb.DrawKey(c, &kb.Keys[i], false)
	}
}

func (kb *Keyboard) DrawKey(c *Canvas, k *Key, pressed bool) {
	r := k.R.Inset(5)
	bg := keyBg
	if k.Kind != kChar {
		bg = keySpec
	}
	if k.Kind == kShift && kb.Shift {
		bg = color.RGBA{90, 90, 130, 255}
	}
	if pressed {
		bg = keyPress
	}
	c.Fill(k.R, kbBg)
	c.Fill(r, bg)
	label, face := k.Label, kb.face
	if k.Kind == kChar && kb.Shift {
		label = toUpper(label)
	}
	if k.Kind != kChar {
		face = kb.small
	}
	if label == " " {
		return
	}
	w := face.Width(label)
	c.Text(face, r.Min.X+(r.Dx()-w)/2, r.Min.Y+(r.Dy()-face.Height())/2+face.Ascent, keyText, bg, label)
}

func toUpper(s string) string {
	if len(s) == 1 && s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0] - 32)
	}
	return s
}
