package main

import (
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"

	"screech/core"
)

const (
	sideW = 248.0
	rows  = 9
	left  = 280.0
	right = 928.0
)

func (a *app) zone(r rect, do func()) bool {
	a.hot = append(a.hot, zone{r, do})
	return r.has(a.mx, a.my)
}

func (a *app) chip(r rect, label string, on bool, accent color.Color, do func()) {
	bg, fg := color.Color(cPanel), color.Color(cText)
	if a.zone(r, do) {
		bg = cHover
	}
	if on {
		bg, fg = accent, cBG
	}
	a.c.box(r, 5, bg)
	a.c.text(med, 14, r.x+r.w/2, r.y+r.h/2, .5, fg, label)
}

func (a *app) Draw(im *ebiten.Image) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w, h := float64(im.Bounds().Dx()), float64(im.Bounds().Dy())
	s := math.Min(w/baseW, h/baseH)
	a.c = canvas{im, s, (w - baseW*s) / 2, (h - baseH*s) / 2}
	a.hot = a.hot[:0]
	im.Fill(cBG)
	if len(a.items) == 0 {
		a.empty()
		return
	}
	a.sidebar()
	a.detail(a.current())
}

func (a *app) empty() {
	c := a.c
	r := rect{40, 40, 880, 560}
	fill := color.Color(cBG)
	if a.zone(r, a.pick) {
		fill = cPanel
	}
	c.frame(r, 12, 1.5, cLine, fill)
	// The whole idea in one picture: music in one ear, timecode in the other.
	for i := 0; i < 96; i++ {
		x := 192 + float64(i)*6
		v := (math.Sin(float64(i)*.35)*.5 + .5) * (math.Sin(float64(i)*.09+1)*.35 + .65)
		c.fill(rect{x, 170 - v*30 - 2, 3, v*60 + 4}, cMusic)
	}
	a.square(rect{192, 224, 576, 40})
	c.text(bold, 34, 480, 352, .5, cText, "Drop a WAV or ProRes MOV")
	c.text(med, 17, 480, 392, .5, cDim, "You get back a WAV with the music on one channel and timecode on the other.")
	c.text(med, 17, 480, 424, .5, cDim, "Click anywhere to browse. Drop in an old striped file to see how it was set up.")
	c.text(med, 13, 480, 574, .5, cDim, "Screech "+version)
}

// square draws a stylised timecode wave: ones flip twice as often as zeros.
func (a *app) square(r rect) {
	bits := []bool{false, false, true, false, true, true, false, true, false, false, true, true, true, false, true, false, false, true, false, true, true, false, false, true}
	x, up, step := r.x, false, r.w/float64(len(bits))
	run := func(w float64) {
		y := r.y + r.h - 3
		if up {
			y = r.y
		}
		a.c.fill(rect{x, y, w + 3, 3}, cTC)
		x += w
		a.c.fill(rect{x, r.y, 3, r.h}, cTC)
		up = !up
	}
	for _, b := range bits {
		if b {
			run(step / 2)
			run(step / 2)
		} else {
			run(step)
		}
	}
}

func (a *app) sidebar() {
	c := a.c
	c.text(bold, 20, 24, 36, 0, cText, "Screech")
	n := len(a.items)
	for i := a.scroll; i < n && i < a.scroll+rows; i++ {
		it := a.items[i]
		r := rect{12, 64 + float64(i-a.scroll)*50, sideW - 12, 46}
		if hover := a.zone(r, func() { a.sel = i }); i == a.sel {
			c.box(r, 6, cHover)
		} else if hover {
			c.box(r, 6, cPanel)
		}
		c.text(med, 14, r.x+12, r.y+15, 0, cText, clip(med, 14, r.w-44, it.name()))
		st, col := it.status()
		c.text(med, 12, r.x+12, r.y+33, 0, col, clip(med, 12, r.w-44, st))
		if r.has(a.mx, a.my) && !it.busy {
			x := rect{r.x + r.w - 28, r.y + 11, 24, 24}
			col := cDim
			if a.zone(x, func() { a.remove(i) }) {
				col = cText
			}
			c.text(med, 17, x.x+12, x.y+12, .5, col, "×")
		}
	}
	if n > rows {
		c.text(med, 12, 24, 530, 0, cDim, fmt.Sprintf("%d–%d of %d (scroll)", a.scroll+1, min(n, a.scroll+rows), n))
	}
	a.chip(rect{12, 572, sideW - 12, 44}, "Add files", false, nil, a.pick)
}

func (a *app) remove(i int) {
	a.items = append(a.items[:i:i], a.items[i+1:]...)
	if a.sel > i || a.sel >= len(a.items) {
		a.sel = max(0, a.sel-1)
	}
	a.scroll = max(0, min(a.scroll, len(a.items)-rows))
}

func (it *item) status() (string, color.Color) {
	switch {
	case it.err != nil:
		return "Can't use this file", cBad
	case it.src == nil:
		return "Reading…", cDim
	case it.busy:
		return "Striping…", cTC
	case it.fail != "":
		return "Didn't work", cBad
	case it.done != nil:
		return "Done and checked", cGood
	case it.rate < 0:
		return "Needs a frame rate", cTC
	}
	r := core.Rates[it.rate]
	return r.Format(it.tc()) + "  " + r.Label, cDim
}

func clock(sec float64) string {
	n := int(math.Round(sec))
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

func (a *app) detail(it *item) {
	c := a.c
	c.text(bold, 20, left, 36, 0, cText, clip(bold, 20, 500, it.name()))
	if it.src == nil {
		msg, col := "Reading the file…", color.Color(cDim)
		if it.err != nil {
			msg, col = sentence(it.err.Error()), cBad
		}
		a.wrap(msg, left, 80, right-left, col)
		return
	}
	kind := []string{"no audio", "mono", "stereo"}
	k := fmt.Sprintf("%d channels", it.src.Channels)
	if it.src.Channels < 3 {
		k = kind[it.src.Channels]
	}
	c.text(med, 14, right, 36, 1, cDim, clock(it.src.Seconds())+"  "+k)

	// Channel lanes. Click the music lane to move timecode there.
	for i := 0; i < 2; i++ {
		r := rect{left, 64 + float64(i)*80, right - left, 72}
		isTC := (i == 1) == a.set.Right
		bg := cPanel
		if !isTC {
			if a.zone(r, func() { a.set.Right = !a.set.Right; a.clearDone() }) {
				bg = cHover
			}
		}
		c.box(r, 8, bg)
		c.text(bold, 22, r.x+26, r.y+36, .5, cText, []string{"L", "R"}[i])
		col, label := cMusic, "Music, mono"
		if isTC {
			col, label = cTC, "Timecode"
		}
		c.text(med, 14, r.x+54, r.y+27, 0, col, label)
		sub := "Click to swap"
		if isTC {
			sub = fmt.Sprintf("%g dB", a.set.Level)
		}
		c.text(med, 12, r.x+54, r.y+46, 0, cDim, sub)
		lane := rect{r.x + 160, r.y + 14, r.w - 180, 44}
		if isTC {
			a.square(rect{lane.x, lane.y + 7, lane.w, 30})
			continue
		}
		bars := int(lane.w / 3)
		for b := 0; b < bars; b++ {
			v := float32(0)
			for j := b * len(it.wave) / bars; j < (b+1)*len(it.wave)/bars; j++ {
				v = max(v, it.wave[j])
			}
			h := math.Max(1.5, math.Min(1, float64(v))*lane.h)
			c.fill(rect{lane.x + float64(b)*3, lane.y + (lane.h-h)/2, 2, h}, cMusic)
		}
	}

	// Start time.
	c.text(med, 14, left, 252, 0, cDim, "Timecode starts at")
	const size = 60
	dw := width(mono, size, "0")
	x := left
	tcRect := rect{left - 6, 268, dw*11 + 12, 72}
	a.zone(tcRect, func() { a.cursor = 0 })
	if a.cursor >= 0 {
		c.frame(tcRect, 8, 1.5, cTC, cPanel)
	}
	for i := 0; i < 8; i++ {
		if i > 0 && i%2 == 0 {
			sep := ":"
			if i == 6 && it.rate >= 0 && core.Rates[it.rate].Drop {
				sep = ";"
			}
			c.text(mono, size, x, 303, 0, cDim, sep)
			x += dw
		}
		r := rect{x, 268, dw, 72}
		a.zone(r, func() { a.cursor = i })
		if a.cursor == i {
			c.fill(rect{x + 2, 331, dw - 4, 3}, cTC)
		}
		c.text(mono, size, x, 303, 0, cTC, string(it.digits[i]))
		x += dw
	}
	hx := tcRect.x + tcRect.w + 24
	c.text(med, 14, hx, 252, 0, cDim, "Hour")
	a.chip(rect{hx, 280, 48, 48}, "−1", false, nil, func() { a.nudge(it, 0, -1) })
	a.chip(rect{hx + 54, 280, 48, 48}, "+1", false, nil, func() { a.nudge(it, 0, 1) })

	// Rate.
	c.text(med, 14, left, 372, 0, cDim, "Frame rate")
	if it.auto != "" {
		c.text(med, 14, left+84, 372, 0, cText, it.auto)
	}
	x = left
	for i, r := range core.Rates {
		w := width(med, 14, r.Label) + 36
		a.chip(rect{x, 388, w, 36}, r.Label, i == it.rate, cTC, func() { it.rate = i; it.auto = ""; a.changed(it) })
		x += w + 6
	}
	c.text(med, 14, left, 454, 0, cDim, "Timecode level")
	for i, v := range []float64{-6, -12, -18} {
		a.chip(rect{left + 110 + float64(i)*76, 436, 70, 36}, fmt.Sprintf("%g dB", v), a.set.Level == v, cTC, func() { a.set.Level = v; a.clearDone() })
	}

	// What's worth knowing, then the button.
	y := 500.0
	if f := it.src.LTC; f != nil {
		side := fmt.Sprintf("channel %d", it.src.LTCChannel+1)
		if it.src.Channels == 2 {
			side = []string{"the left", "the right"}[it.src.LTCChannel]
		}
		msg := fmt.Sprintf("Already striped: starts %s, %s fps, on %s.", f.Rate.Format(f.Start), f.Rate.Label, side)
		if f.Breaks > 0 {
			msg += fmt.Sprintf(" It jumps %d times.", f.Breaks)
		}
		c.text(med, 14, left, y, 0, cTC, msg)
		a.chip(rect{right - 150, y - 16, 150, 32}, "Copy to all files", false, nil, func() { a.copyFrom(it) })
	} else if len(it.src.Notes) > 0 {
		c.text(med, 14, left, y, 0, cTC, it.src.Notes[0])
	}

	btn := rect{left, 572, 176, 44}
	ready := 0
	for _, q := range a.items {
		if !q.busy && q.done == nil && q.problem() == "" {
			ready++
		}
	}
	prob := it.problem()
	switch {
	case it.busy:
		c.box(btn, 6, cPanel)
		c.text(bold, 16, btn.x+btn.w/2, btn.y+22, .5, cDim, "Striping…")
	case prob != "":
		c.box(btn, 6, cPanel)
		c.text(bold, 16, btn.x+btn.w/2, btn.y+22, .5, cDim, "Stripe it")
		a.wrap(prob, left, 545, right-left, cTC)
	default:
		bg := cText
		if a.zone(btn, func() { a.export([]*item{it}) }) {
			bg = rgb(0xFFFFFF)
		}
		c.box(btn, 6, bg)
		c.text(bold, 16, btn.x+btn.w/2, btn.y+22, .5, cBG, "Stripe it")
	}
	if ready > 1 {
		a.chip(rect{left + 186, 572, 140, 44}, fmt.Sprintf("Stripe all %d", ready), false, nil, func() {
			var l []*item
			for _, q := range a.items {
				if q.done == nil {
					l = append(l, q)
				}
			}
			a.export(l)
		})
	}
	if it.fail != "" {
		a.wrap(sentence(it.fail), left, 536, right-left, cBad)
	}
	if d := it.done; d != nil {
		r := core.Rates[it.rate]
		c.text(med, 14, left, 545, 0, cGood, clip(med, 14, right-left, fmt.Sprintf("Read back OK, %s to %s.  %s", r.Format(d.First), r.Format(d.Last), base(d.Path))))
		show := "Show in Explorer"
		if mac {
			show = "Show in Finder"
		}
		a.chip(rect{right - 160, 572, 160, 44}, show, false, nil, func() { reveal(d.Path) })
	}
}

func (a *app) clearDone() {
	for _, q := range a.items {
		if !q.busy {
			a.changed(q)
		}
	}
}

// copyFrom applies the settings found in a striped file to everything.
func (a *app) copyFrom(it *item) {
	f := it.src.LTC
	a.set.Right = it.src.LTCChannel != 0
	d := fmt.Sprintf("%02d%02d%02d%02d", f.Start.H, f.Start.M, f.Start.S, f.Start.F)
	a.set.Start = d
	for _, q := range a.items {
		if q.busy {
			continue
		}
		copy(q.digits[:], d)
		// Never override the rate of a video: that has to match its picture.
		if q.src == nil || q.src.VideoFPS == 0 {
			q.setRate(f.Rate)
			q.auto = "Copied from " + clip(med, 14, 300, it.name()) + "."
		}
	}
	a.clearDone()
}

func (a *app) wrap(s string, x, y, w float64, col color.Color) {
	line, start := "", 0
	flush := func() { a.c.text(med, 14, x, y, 0, col, line); y += 20; line = "" }
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != ' ' {
			continue
		}
		word := s[start:i]
		start = i + 1
		t := word
		if line != "" {
			t = line + " " + word
		}
		if width(med, 14, t) > w {
			flush()
			t = word
		}
		line = t
	}
	flush()
}

var mac = runtime.GOOS == "darwin"

func sentence(s string) string {
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.ContainsRune(".?!", rune(s[len(s)-1])) {
		s += "."
	}
	return s
}

func base(p string) string { return filepath.Base(p) }
