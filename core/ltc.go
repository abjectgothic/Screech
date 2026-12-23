package core

import "math"

// frameBits lays out one 80-bit SMPTE 12M LTC word.
func frameBits(t TC, r Rate) [80]bool {
	var b [80]bool
	put := func(at, n, v int) {
		for i := 0; i < n; i++ {
			b[at+i] = v>>i&1 == 1
		}
	}
	put(0, 4, t.F%10)
	put(8, 2, t.F/10)
	b[10] = r.Drop
	put(16, 4, t.S%10)
	put(24, 3, t.S/10)
	put(32, 4, t.M%10)
	put(40, 3, t.M/10)
	put(48, 4, t.H%10)
	put(56, 2, t.H/10)
	put(64, 16, 0xBFFC) // sync word 0011 1111 1111 1101
	// The polarity bit makes the count of zeros even, so every frame starts
	// with the same polarity. It lives in a different place at 25 fps.
	ones := 0
	for _, v := range b {
		if v {
			ones++
		}
	}
	if ones%2 == 1 {
		if r.Nominal == 25 {
			b[59] = true
		} else {
			b[27] = true
		}
	}
	return b
}

// EncodeLTC makes n samples of timecode counting up from start (a frame
// count). Edges land on exact fractional sample positions, so it never drifts.
func EncodeLTC(r Rate, start, n, sr int, level float64) []float32 {
	out := make([]float32, n)
	spf := r.SamplesPerFrame(sr)
	half := 34e-6 * float64(sr) // 40 us rise time (10-90%), per SMPTE 12M
	pol := -1.0
	pos := 0 // samples already written
	edge := func(at float64) {
		a, z := int(math.Ceil(at-half)), int(math.Ceil(at+half))
		for ; pos < a && pos < n; pos++ {
			out[pos] = float32(pol * level)
		}
		for ; pos < z && pos < n; pos++ {
			out[pos] = float32(pol * level * math.Cos(math.Pi*(float64(pos)-at+half)/(2*half)))
		}
		pol = -pol
	}
	for k := 0; pos < n; k++ {
		bits := frameBits(r.ToTC(start+k), r)
		for i, one := range bits {
			edge((float64(k) + float64(i)/80) * spf)
			if one {
				edge((float64(k) + (float64(i)+.5)/80) * spf)
			}
		}
	}
	return out
}

// Read is one timecode frame found in audio.
type Read struct {
	TC   TC
	Drop bool
	Pos  float64 // sample where the frame starts
}

// DecodeLTC finds every complete timecode frame in a channel.
func DecodeLTC(x []float32, sr int) []Read {
	var out []Read
	var bits [80]bool
	var starts [80]float64
	count := 0
	push := func(v bool, at float64) {
		copy(bits[:], bits[1:])
		copy(starts[:], starts[1:])
		bits[79], starts[79] = v, at
		count++
		if count < 80 {
			return
		}
		for i := 0; i < 16; i++ {
			if bits[64+i] != (0xBFFC>>i&1 == 1) {
				return
			}
		}
		get := func(at, n int) (v int) {
			for i := 0; i < n; i++ {
				if bits[at+i] {
					v |= 1 << i
				}
			}
			return
		}
		t := TC{get(56, 2)*10 + get(48, 4), get(40, 3)*10 + get(32, 4), get(24, 3)*10 + get(16, 4), get(8, 2)*10 + get(0, 4)}
		if t.H < 24 && t.M < 60 && t.S < 60 && t.F < 30 {
			out = append(out, Read{t, bits[10], starts[0]})
		}
		count = 0
	}
	// A full bit is 20-25 samples at 48 kHz and a half bit 10-12.5, so one
	// fixed split works for every rate.
	split, tooLong, tooShort := float64(sr)*16/48000, float64(sr)*32/48000, float64(sr)*5/48000
	env, decay := 0.0, math.Exp(-1/(0.01*float64(sr)))
	state, last, cross := 0, -1.0, 0.0
	halfAt := -1.0
	for i, s := range x {
		v := float64(s)
		env = math.Max(math.Abs(v), env*decay)
		if i > 0 && (v >= 0) != (x[i-1] >= 0) {
			p := float64(x[i-1])
			cross = float64(i-1) + p/(p-v)
		}
		now := state
		if th := env * .35; env > .0005 {
			if v > th {
				now = 1
			} else if v < -th {
				now = -1
			}
		}
		if now == state {
			continue
		}
		state = now
		at := cross
		d := at - last
		switch {
		case last < 0 || d > tooLong || d < tooShort:
			count, halfAt = 0, -1
		case d > split:
			if halfAt >= 0 { // out of step: resync here
				count, halfAt = 0, -1
			}
			push(false, last)
		case halfAt >= 0:
			push(true, halfAt)
			halfAt = -1
		default:
			halfAt = last
		}
		last = at
	}
	return out
}

// Found describes timecode detected in a channel.
type Found struct {
	Rate     Rate
	RateSure bool
	First    TC
	FirstPos float64 // sample position of the first complete frame
	Start    TC      // timecode at the top of the file
	Frames   int
	Breaks   int // places where the count jumps
}

// FindLTC looks for a real run of timecode in a channel, or returns nil.
func FindLTC(x []float32, sr int) *Found {
	rd := DecodeLTC(x, sr)
	if len(rd) < 10 {
		return nil
	}
	steps, sum := 0, 0.0
	for i := 1; i < len(rd); i++ {
		d := rd[i].Pos - rd[i-1].Pos
		if fps := float64(sr) / d; fps > 23 && fps < 31 {
			steps++
			sum += d
		}
	}
	if steps < 9 || steps*2 < len(rd) {
		return nil
	}
	fps := float64(sr) / (sum / float64(steps))
	f := &Found{First: rd[0].TC, FirstPos: rd[0].Pos, Frames: len(rd)}
	best := math.Inf(1)
	for _, r := range Rates {
		if r.Nominal == 30 && r.Den == 1001 && r.Drop != rd[0].Drop {
			continue
		}
		if d := math.Abs(r.FPS() - fps); d < best {
			best, f.Rate = d, r
		}
	}
	f.RateSure = best < .008
	for i := 1; i < len(rd); i++ {
		if (f.Rate.ToFrames(rd[i-1].TC)+1)%f.Rate.FramesPerDay() != f.Rate.ToFrames(rd[i].TC) {
			f.Breaks++
		}
	}
	back := int(math.Round(f.FirstPos / f.Rate.SamplesPerFrame(sr)))
	f.Start = f.Rate.ToTC(f.Rate.ToFrames(f.First) - back)
	return f
}
