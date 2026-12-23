// Package core does the audio and timecode work behind Screech.
package core

import (
	"fmt"
	"math"
	"strings"
)

// Rate is a timecode rate. Num/Den is the true frames per second.
type Rate struct {
	Num, Den int
	Nominal  int // frames counted per timecode second
	Drop     bool
	Label    string
	Slug     string
}

var Rates = []Rate{
	{24000, 1001, 24, false, "23.976", "23976"},
	{24, 1, 24, false, "24", "24"},
	{25, 1, 25, false, "25", "25"},
	{30000, 1001, 30, false, "29.97 NDF", "2997NDF"},
	{30000, 1001, 30, true, "29.97 DF", "2997DF"},
	{30, 1, 30, false, "30", "30"},
}

func (r Rate) FPS() float64 { return float64(r.Num) / float64(r.Den) }

// SamplesPerFrame is the exact, fractional length of a timecode frame.
func (r Rate) SamplesPerFrame(sr int) float64 { return float64(sr) * float64(r.Den) / float64(r.Num) }

// RateForVideo picks the timecode rate for a video frame rate. LTC tops out
// at 30, so 48/50/59.94/60 fps video uses the half rate.
func RateForVideo(fps float64, drop bool) (r Rate, halved, ok bool) {
	try := func(f float64) (Rate, bool) {
		for _, r := range Rates {
			if math.Abs(r.FPS()-f) < 0.005 && (r.Drop == drop || r.Den == 1 || r.Nominal != 30) {
				return r, true
			}
		}
		return Rate{}, false
	}
	if r, ok = try(fps); ok {
		return r, false, true
	}
	if r, ok = try(fps / 2); ok {
		return r, true, true
	}
	return Rate{}, false, false
}

// FramesPerDay is where the clock rolls over to 00:00:00:00.
func (r Rate) FramesPerDay() int {
	if r.Drop {
		return 2589408
	}
	return r.Nominal * 86400
}

// TC is a timecode address.
type TC struct{ H, M, S, F int }

func (r Rate) Format(t TC) string {
	sep := ":"
	if r.Drop {
		sep = ";"
	}
	return fmt.Sprintf("%02d:%02d:%02d%s%02d", t.H, t.M, t.S, sep, t.F)
}

// ToTC converts a frame count since midnight to an address.
func (r Rate) ToTC(n int) TC {
	d := r.FramesPerDay()
	n = ((n % d) + d) % d
	if r.Drop {
		tens, rest := n/17982, n%17982
		n += 18 * tens
		if rest >= 2 {
			n += 2 * ((rest - 2) / 1798)
		}
	}
	f := r.Nominal
	return TC{n / (f * 3600), n / (f * 60) % 60, n / f % 60, n % f}
}

// ToFrames converts an address to a frame count since midnight.
func (r Rate) ToFrames(t TC) int {
	n := ((t.H*60+t.M)*60+t.S)*r.Nominal + t.F
	if r.Drop {
		m := t.H*60 + t.M
		n -= 2 * (m - m/10)
	}
	return n
}

// Check reports why an address can't exist at this rate.
func (r Rate) Check(t TC) error {
	switch {
	case t.H > 23:
		return fmt.Errorf("hours only go up to 23")
	case t.M > 59:
		return fmt.Errorf("minutes only go up to 59")
	case t.S > 59:
		return fmt.Errorf("seconds only go up to 59")
	case t.F >= r.Nominal:
		return fmt.Errorf("frames only go up to %d at %s", r.Nominal-1, r.Label)
	case r.Drop && t.S == 0 && t.F < 2 && t.M%10 != 0:
		return fmt.Errorf("drop-frame skips that number; use frame 02")
	}
	return nil
}

// ParseTC reads "01:00:00:00", "01:00:00;00" or bare digits "01000000".
func ParseTC(s string) (TC, error) {
	d := strings.Map(func(c rune) rune {
		if c >= '0' && c <= '9' {
			return c
		}
		if strings.ContainsRune(":;. ", c) {
			return -1
		}
		return 'x'
	}, s)
	if len(d) != 8 || strings.Contains(d, "x") {
		return TC{}, fmt.Errorf("timecode should look like 01:00:00:00")
	}
	n := func(i int) int { return int(d[i]-'0')*10 + int(d[i+1]-'0') }
	return TC{n(0), n(2), n(4), n(6)}, nil
}
