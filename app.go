package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/ncruces/zenity"

	"screech/core"
)

type item struct {
	path   string
	src    *core.Source
	err    error
	wave   []float32 // peaks for the picture
	rate   int       // index into core.Rates, -1 = not chosen
	auto   string    // where the rate came from
	digits [8]byte
	busy   bool
	done   *core.Result
	fail   string
}

func (it *item) name() string { return filepath.Base(it.path) }

func (it *item) tc() core.TC { t, _ := core.ParseTC(string(it.digits[:])); return t }

// problem says what stops this file from being striped, or "".
func (it *item) problem() string {
	switch {
	case it.err != nil:
		return it.err.Error()
	case it.src == nil:
		return "Reading the file…"
	case it.rate < 0:
		return "Pick a frame rate. An audio file doesn't say which one it needs."
	}
	if e := core.Rates[it.rate].Check(it.tc()); e != nil {
		return "Start time: " + e.Error() + "."
	}
	return ""
}

type settings struct {
	Start string
	Right bool
	Level float64
	Dir   string
}

type app struct {
	mu     sync.Mutex
	items  []*item
	sel    int
	set    settings
	cursor int // digit being edited, -1 = none
	hot    []zone
	mx, my float64
	scroll int
	c      canvas
	work   chan func()
	saved  settings
}

type zone struct {
	r  rect
	do func()
}

func configPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "Screech", "settings.json")
}

func newApp() *app {
	a := &app{cursor: -1, set: settings{Start: "01000000", Right: true, Level: -12}, work: make(chan func(), 4096)}
	if b, err := os.ReadFile(configPath()); err == nil {
		s := a.set
		if json.Unmarshal(b, &s) == nil {
			if _, err := core.ParseTC(s.Start); err == nil && len(s.Start) == 8 && s.Level <= 0 && s.Level >= -30 {
				a.set = s
			}
		}
	}
	a.saved = a.set
	// One file at a time: these can be big, and disks like it that way.
	go func() {
		for f := range a.work {
			f()
		}
	}()
	return a
}

func (a *app) save() {
	if a.set == a.saved {
		return
	}
	a.saved = a.set
	if p := configPath(); p != "" {
		b, _ := json.Marshal(a.set)
		if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
			_ = os.WriteFile(p, b, 0o644)
		}
	}
}

// add queues files. Call it without holding the lock.
func (a *app) add(paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range paths {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		it := &item{path: p, rate: -1}
		copy(it.digits[:], a.set.Start)
		a.items = append(a.items, it)
		a.sel = len(a.items) - 1
		a.scroll = max(0, len(a.items)-rows)
		a.cursor = -1
		a.work <- func() { a.load(it) }
	}
}

func (a *app) load(it *item) {
	src, err := core.Load(it.path)
	a.mu.Lock()
	defer a.mu.Unlock()
	if it.src, it.err = src, err; err != nil {
		return
	}
	const n = 600
	it.wave = make([]float32, n)
	for i, v := range src.Mono {
		k := min(n-1, i*n/src.Samples)
		it.wave[k] = max(it.wave[k], v, -v)
	}
	if f := src.LTC; f != nil && f.RateSure && src.VideoFPS == 0 {
		it.setRate(f.Rate)
		it.auto = "Read from the timecode already in the file."
	}
	if src.VideoFPS > 0 {
		r, half, ok := core.RateForVideo(src.VideoFPS, src.HasVideoTC && src.VideoDrop)
		if ok {
			it.setRate(r)
			it.auto = fmt.Sprintf("Set from the video (%s fps).", short(src.VideoFPS))
			if half {
				it.auto = fmt.Sprintf("The video is %s fps. Timecode runs at half that.", short(src.VideoFPS))
			}
			if r.Nominal == 30 && r.Den == 1001 && !src.HasVideoTC {
				it.auto = "The video is 29.97. It doesn't say drop or non-drop, so ask."
			}
		} else {
			it.auto = fmt.Sprintf("The video is %s fps, which has no matching timecode.", short(src.VideoFPS))
		}
	}
}

func short(f float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", f), "0"), ".")
}

func (it *item) setRate(r core.Rate) {
	for i, q := range core.Rates {
		if q == r {
			it.rate = i
		}
	}
}

func (a *app) export(list []*item) {
	for _, it := range list {
		if it.busy || it.problem() != "" {
			continue
		}
		it.busy, it.done, it.fail = true, nil, ""
		o := core.Options{Rate: core.Rates[it.rate], Start: it.tc(), LTCRight: a.set.Right, LevelDB: a.set.Level}
		a.work <- func() {
			r, err := core.Export(it.src, o)
			a.mu.Lock()
			defer a.mu.Unlock()
			it.busy, it.done = false, r
			if err != nil {
				it.fail = err.Error()
			}
		}
	}
}

func (a *app) pick() {
	dir := a.set.Dir
	go func() {
		p, err := zenity.SelectFileMultiple(zenity.Title("Choose audio or video"), zenity.Filename(dir),
			zenity.FileFilters{{Name: "WAV and MOV", Patterns: []string{"*.wav", "*.mov", "*.mp4"}, CaseFold: true}})
		if err != nil || len(p) == 0 {
			return
		}
		a.mu.Lock()
		a.set.Dir = filepath.Dir(p[0]) + string(filepath.Separator)
		a.mu.Unlock()
		a.add(p)
	}()
}

func reveal(p string) {
	switch runtime.GOOS {
	case "windows":
		revealWindows(p)
	case "darwin":
		_ = exec.Command("open", "-R", p).Start()
	default:
		_ = exec.Command("xdg-open", filepath.Dir(p)).Start()
	}
}

func (a *app) current() *item {
	if a.sel >= 0 && a.sel < len(a.items) {
		return a.items[a.sel]
	}
	return nil
}

func (a *app) changed(it *item) {
	it.done, it.fail = nil, ""
}

func (a *app) Update() error {
	if d := ebiten.DroppedFiles(); d != nil {
		var paths []string
		if ents, err := fs.ReadDir(d, "."); err == nil {
			for _, e := range ents {
				if p, ok := e.(ebiten.AbsPather); ok {
					paths = append(paths, p.AbsPath())
				}
			}
		}
		a.add(paths)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	x, y := ebiten.CursorPosition()
	if a.c.s > 0 {
		a.mx, a.my = (float64(x)-a.c.ox)/a.c.s, (float64(y)-a.c.oy)/a.c.s
	}
	_, wy := ebiten.Wheel()
	if wy != 0 && a.mx < sideW {
		a.scroll = max(0, min(len(a.items)-rows, a.scroll-int(math.Copysign(1, wy))))
	}
	shape := ebiten.CursorShapeDefault
	for _, z := range a.hot {
		if z.r.has(a.mx, a.my) {
			shape = ebiten.CursorShapePointer
		}
	}
	ebiten.SetCursorShape(shape)
	if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft) {
		a.cursor = -1
		// Last drawn is on top.
		for i := len(a.hot) - 1; i >= 0; i-- {
			if a.hot[i].r.has(a.mx, a.my) {
				a.hot[i].do()
				break
			}
		}
	}
	a.keys()
	a.save()
	return nil
}

func (a *app) keys() {
	it := a.current()
	press := inpututil.IsKeyJustPressed
	if a.cursor < 0 || it == nil {
		if press(ebiten.KeyEnter) && it != nil {
			a.export([]*item{it})
		}
		return
	}
	for _, r := range ebiten.AppendInputChars(nil) {
		if r >= '0' && r <= '9' {
			it.digits[a.cursor] = byte(r)
			a.cursor = min(7, a.cursor+1)
			a.setStart(it)
		}
	}
	switch {
	case press(ebiten.KeyArrowLeft), press(ebiten.KeyBackspace):
		a.cursor = max(0, a.cursor-1)
	case press(ebiten.KeyArrowRight):
		a.cursor = min(7, a.cursor+1)
	case press(ebiten.KeyArrowUp):
		a.nudge(it, a.cursor/2, 1)
	case press(ebiten.KeyArrowDown):
		a.nudge(it, a.cursor/2, -1)
	case press(ebiten.KeyEnter), press(ebiten.KeyNumpadEnter), press(ebiten.KeyEscape):
		a.cursor = -1
	}
}

func (a *app) setStart(it *item) {
	a.changed(it)
	// New files start from the last valid time you typed.
	if t := it.tc(); t.H < 24 && t.M < 60 && t.S < 60 && t.F < 24 {
		a.set.Start = string(it.digits[:])
	}
}

func (a *app) nudge(it *item, pair, by int) {
	top := []int{24, 60, 60, 30}[pair]
	if pair == 3 && it.rate >= 0 {
		top = core.Rates[it.rate].Nominal
	}
	v := int(it.digits[pair*2]-'0')*10 + int(it.digits[pair*2+1]-'0')
	v = ((v+by)%top + top) % top
	it.digits[pair*2], it.digits[pair*2+1] = byte('0'+v/10), byte('0'+v%10)
	a.setStart(it)
}

func (a *app) Layout(w, h int) (int, int) { panic("LayoutF is used") }

func (a *app) LayoutF(w, h float64) (float64, float64) {
	k := ebiten.Monitor().DeviceScaleFactor()
	return math.Ceil(w * k), math.Ceil(h * k)
}
