package core

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// OutRate is the sample rate of every exported file.
const OutRate = 48000

// Source is a loaded file, already mixed down to mono.
type Source struct {
	Path       string
	Mono       []float32 // at OutRate
	Samples    int       // output length at OutRate
	VideoFPS   float64   // 0 for audio files
	VideoDrop  bool
	HasVideoTC bool
	Channels   int
	InRate     int
	LTC        *Found // timecode already in the file
	LTCChannel int
	Notes      []string // things the person should know
}

func (s *Source) Seconds() float64 { return float64(s.Samples) / OutRate }

func peak(x []float32) (p float32) {
	for _, v := range x {
		p = max(p, v, -v)
	}
	return
}

func rms(x []float32) float64 {
	s := 0.0
	for _, v := range x {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(max(len(x), 1)))
}

// Load reads a WAV or MOV, sets aside any timecode it finds, and mixes the
// rest to mono.
func Load(path string) (*Source, error) {
	s := &Source{Path: path, LTCChannel: -1}
	var ch [][]float32
	var err error
	seconds := 0.0
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav", ".wave", ".bwf":
		ch, s.InRate, err = readWAV(path)
	case ".mov", ".mp4", ".m4v", ".qt":
		var m movInfo
		m, err = readMOV(path)
		if errors.Is(err, errNeedsFFmpeg) {
			ch, s.InRate, err = viaFFmpeg(path, m.codec)
		} else {
			ch, s.InRate = m.ch, m.sr
		}
		s.VideoFPS, s.VideoDrop, s.HasVideoTC, seconds = m.fps, m.drop, m.hasTC, m.seconds
	default:
		err = errors.New("I only take WAV and MOV files")
	}
	if err != nil {
		return nil, err
	}
	s.Channels = len(ch)
	if s.InRate == 0 {
		s.InRate = OutRate
	}
	n := 0
	var use [][]float32
	level := 0.0
	for i, x := range ch {
		n = max(n, len(x))
		if f := FindLTC(x, s.InRate); f != nil {
			if s.LTC == nil {
				s.LTC, s.LTCChannel = f, i
			}
			continue
		}
		if peak(x) > 1e-4 {
			use = append(use, x)
			level += rms(x) * rms(x)
		}
	}
	mono := make([]float32, n)
	for _, x := range use {
		for i, v := range x {
			mono[i] += v / float32(len(use))
		}
	}
	switch {
	case len(ch) == 0:
		s.Notes = append(s.Notes, "No audio in this file. The other channel will be silent.")
	case len(use) == 0:
		s.Notes = append(s.Notes, "The audio is silent, so the other channel will be too.")
	case len(use) > 1 && rms(mono) < .3*math.Sqrt(level/float64(len(use))):
		s.Notes = append(s.Notes, "Left and right cancel each other out in mono. Get this mix checked.")
	}
	if len(use) > 2 {
		s.Notes = append(s.Notes, fmt.Sprintf("Mixed %d channels down to one.", len(use)))
	}
	if s.InRate != OutRate {
		mono = resample(mono, s.InRate, OutRate)
	}
	s.Mono, s.Samples = mono, len(mono)
	// Cover the whole picture. Ignore an audio tail shorter than a frame.
	if v := int(math.Round(seconds * OutRate)); v > 0 && s.Samples < v+int(OutRate/s.VideoFPS) {
		s.Samples = v
	}
	if s.Samples == 0 {
		return nil, errors.New("this file is empty")
	}
	return s, nil
}

func viaFFmpeg(path, codec string) ([][]float32, int, error) {
	exe, err := findFFmpeg()
	if err != nil {
		return nil, 0, fmt.Errorf("the audio in this video is compressed (%s). Render with uncompressed audio, or use a WAV", strings.TrimSpace(codec))
	}
	dir, err := os.MkdirTemp("", "screech")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "a.wav")
	cmd := exec.Command(exe, "-v", "error", "-i", path, "-vn", "-c:a", "pcm_f32le", "-rf64", "auto", tmp)
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, 0, fmt.Errorf("couldn't decode the audio: %s", strings.TrimSpace(string(out)))
	}
	return readWAV(tmp)
}

// findFFmpeg looks on the PATH, then where Homebrew and MacPorts put it:
// an app opened from the Finder on a Mac gets a PATH without those folders.
func findFFmpeg() (string, error) {
	exe, err := exec.LookPath("ffmpeg")
	if err == nil {
		return exe, nil
	}
	for _, p := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg", "/opt/local/bin/ffmpeg"} {
		if st, e := os.Stat(p); e == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", err
}

// resample is a windowed-sinc converter with exact rational timing.
func resample(x []float32, from, to int) []float32 {
	a, b := from, to
	for b != 0 {
		a, b = b, a%b
	}
	up, down := to/a, from/a
	cut := math.Min(1, float64(to)/float64(from)) * .97
	const zeros = 48
	half := int(math.Ceil(zeros / cut))
	taps := make([][]float32, up)
	for p := range taps {
		taps[p] = make([]float32, 2*half)
		sum := 0.0
		w := make([]float64, 2*half)
		for i := range w {
			t := float64(i-half+1) - float64(p)/float64(up)
			v := cut
			if t != 0 {
				v = math.Sin(math.Pi*t*cut) / (math.Pi * t)
			}
			u := t / float64(half)
			if u > -1 && u < 1 {
				v *= .42 + .5*math.Cos(math.Pi*u) + .08*math.Cos(2*math.Pi*u)
			} else {
				v = 0
			}
			w[i] = v
			sum += v
		}
		for i := range w {
			taps[p][i] = float32(w[i] / sum)
		}
	}
	out := make([]float32, (len(x)*up+down-1)/down)
	for i := range out {
		at := i * down
		c, h := at/up, taps[at%up]
		lo := c - half + 1
		var v float32
		for k := max(0, -lo); k < len(h) && lo+k < len(x); k++ {
			v += h[k] * x[lo+k]
		}
		out[i] = v
	}
	return out
}

// Options are the choices for one export.
type Options struct {
	Rate     Rate
	Start    TC
	LTCRight bool
	LevelDB  float64
	OutDir   string // empty = beside the source
}

// Result is a finished, checked export.
type Result struct {
	Path        string
	First, Last TC
	Frames      int
}

// OutName is the file name for an export.
func OutName(src string, o Options) string {
	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	side := "L"
	if o.LTCRight {
		side = "R"
	}
	t := o.Start
	return fmt.Sprintf("%s_LTC-%s_%02d-%02d-%02d-%02d_%s", base, side, t.H, t.M, t.S, t.F, o.Rate.Slug)
}

// Export writes the striped WAV, then reads it back off disk and proves the
// timecode is right before calling it done. It never overwrites a file.
func Export(s *Source, o Options) (*Result, error) {
	if err := o.Rate.Check(o.Start); err != nil {
		return nil, err
	}
	start := o.Rate.ToFrames(o.Start)
	ltc := EncodeLTC(o.Rate, start, s.Samples, OutRate, math.Pow(10, o.LevelDB/20))
	music := make([]float32, s.Samples)
	copy(music, s.Mono)
	ch := [][]float32{ltc, music}
	tcAt := 0
	if o.LTCRight {
		ch, tcAt = [][]float32{music, ltc}, 1
	}
	dir := o.OutDir
	if dir == "" {
		dir = filepath.Dir(s.Path)
	}
	name := filepath.Join(dir, OutName(s.Path, o))
	path := name + ".wav"
	for i := 2; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		} else if err != nil {
			return nil, err
		}
		path = fmt.Sprintf("%s_%d.wav", name, i)
	}
	tmp := path + ".partial"
	if err := writeWAV(tmp, ch, OutRate); err != nil {
		os.Remove(tmp)
		return nil, fmt.Errorf("couldn't save the file: %w", err)
	}
	r, err := verify(tmp, tcAt, start, music, o.Rate)
	if err != nil {
		os.Remove(tmp)
		return nil, fmt.Errorf("the finished file failed its check, so I threw it away: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	r.Path = path
	return r, nil
}

func verify(path string, tcAt, start int, music []float32, rate Rate) (*Result, error) {
	ch, sr, err := readWAV(path)
	if err != nil {
		return nil, err
	}
	if len(ch) != 2 || sr != OutRate || len(ch[0]) != len(music) {
		return nil, errors.New("wrong length or format")
	}
	spf := rate.SamplesPerFrame(sr)
	rd := DecodeLTC(ch[tcAt], sr)
	// The final frame can't be read when the file ends on or inside it.
	if whole := int(float64(len(music)) / spf); len(rd) < whole-1 || len(rd) == 0 {
		return nil, fmt.Errorf("read %d timecode frames, expected %d", len(rd), whole)
	}
	for i, r := range rd {
		if want := rate.ToTC(start + i); r.TC != want || r.Drop != rate.Drop {
			return nil, fmt.Errorf("frame %d reads %s instead of %s", i, rate.Format(r.TC), rate.Format(want))
		}
		// The very first edge has nothing before it to cross from.
		if i > 0 && math.Abs(r.Pos-float64(i)*spf) > 1 {
			return nil, fmt.Errorf("frame %d is out of time", i)
		}
	}
	for i, v := range ch[1-tcAt] {
		if d := v - max(-1, min(1, music[i])); d > 1e-6 || d < -1e-6 {
			return nil, errors.New("the audio channel doesn't match the source")
		}
	}
	return &Result{First: rd[0].TC, Last: rd[len(rd)-1].TC, Frames: len(rd)}, nil
}
