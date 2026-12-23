package core

import (
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func tone(n, sr int, hz, a float64) []float32 {
	x := make([]float32, n)
	for i := range x {
		x[i] = float32(a * math.Sin(2*math.Pi*hz*float64(i)/float64(sr)))
	}
	return x
}

func TestCounting(t *testing.T) {
	for _, r := range Rates {
		seen := TC{-1, 0, 0, 0}
		for n := 0; n < r.FramesPerDay(); n++ {
			tc := r.ToTC(n)
			if r.ToFrames(tc) != n || r.Check(tc) != nil || tc == seen {
				t.Fatalf("%s frame %d -> %v", r.Label, n, tc)
			}
			seen = tc
		}
		if (r.ToTC(r.FramesPerDay()) != TC{}) {
			t.Fatal("no midnight wrap")
		}
	}
	df := Rates[4]
	if got := df.Format(df.ToTC(1800)); got != "00:01:00;02" {
		t.Fatal(got)
	}
	if got := df.ToFrames(TC{1, 0, 0, 0}); got != 107892 {
		t.Fatal(got)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, r := range Rates {
		for _, start := range []TC{{1, 0, 0, 0}, {0, 59, 50, 0}, {23, 59, 55, 0}} {
			x := EncodeLTC(r, r.ToFrames(start), 48000*40, 48000, .25)
			f := FindLTC(x, 48000)
			if f == nil || f.Rate != r || f.Start != start || f.Breaks != 0 || !f.RateSure {
				t.Fatalf("%s %v: %+v", r.Label, start, f)
			}
			if inv := append([]float32{}, x...); true {
				for i := range inv {
					inv[i] *= -.02
				}
				if f := FindLTC(inv, 48000); f == nil || f.Start != start {
					t.Fatal("inverted or quiet timecode not read")
				}
			}
		}
	}
}

func TestMusicIsNotTimecode(t *testing.T) {
	x := make([]float32, 48000*60)
	for i := range x {
		x[i] = float32(rand.Float64()*2 - 1)
	}
	for _, y := range [][]float32{x, tone(48000*20, 48000, 1200, .5), tone(48000*20, 48000, 2400, .5)} {
		if f := FindLTC(y, 48000); f != nil {
			t.Fatalf("%+v", f)
		}
	}
}

func TestExport(t *testing.T) {
	d := t.TempDir()
	in := filepath.Join(d, "song.wav")
	for _, sr := range []int{44100, 48000, 96000} {
		n := sr * 12
		if err := writeWAV(in, [][]float32{tone(n, sr, 440, .5), tone(n, sr, 440, .3)}, sr); err != nil {
			t.Fatal(err)
		}
		s, err := Load(in)
		if err != nil {
			t.Fatal(err)
		}
		if s.Samples != 48000*12 {
			t.Fatal(sr, s.Samples)
		}
		worst := 0.0
		for i := 1000; i < s.Samples-1000; i++ {
			worst = max(worst, math.Abs(float64(s.Mono[i])-.4*math.Sin(2*math.Pi*440*float64(i)/48000)))
		}
		if worst > 1e-4 {
			t.Fatalf("mixdown at %d off by %g", sr, worst)
		}
		for _, right := range []bool{true, false} {
			for _, r := range Rates {
				res, err := Export(s, Options{Rate: r, Start: TC{1, 0, 0, 0}, LTCRight: right, LevelDB: -12})
				if err != nil {
					t.Fatal(r.Label, err)
				}
				// Feed the result back in: it must find the timecode and keep it out of the mix.
				b, err := Load(res.Path)
				if err != nil {
					t.Fatal(err)
				}
				if b.LTC == nil || b.LTC.Rate != r || (b.LTC.Start != TC{1, 0, 0, 0}) || (b.LTCChannel == 1) != right {
					t.Fatalf("%+v", b.LTC)
				}
				for i, v := range b.Mono {
					if math.Abs(float64(v-s.Mono[i])) > 1e-6 {
						t.Fatal("timecode leaked into the mix")
					}
				}
			}
		}
	}
	a, _ := os.ReadDir(d)
	if len(a) != 1+3*12 {
		t.Fatal("overwrote something", len(a))
	}
}

func TestOutOfPhaseWarning(t *testing.T) {
	in := filepath.Join(t.TempDir(), "x.wav")
	writeWAV(in, [][]float32{tone(96000, 48000, 440, .5), tone(96000, 48000, 440, -.49)}, 48000)
	s, err := Load(in)
	if err != nil || len(s.Notes) != 1 {
		t.Fatal(err, s.Notes)
	}
}

func TestVideoRates(t *testing.T) {
	for fps, want := range map[float64]string{23.976: "23.976", 29.97: "29.97 NDF", 59.94: "29.97 NDF", 60: "30", 50: "25", 24: "24"} {
		if r, _, ok := RateForVideo(fps, false); !ok || r.Label != want {
			t.Fatal(fps, r.Label)
		}
	}
	if _, _, ok := RateForVideo(15.5, false); ok {
		t.Fatal("made up a rate")
	}
}
