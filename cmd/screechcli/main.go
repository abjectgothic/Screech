// Command screechcli runs Screech without a window, for scripts and tests.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"screech/core"
)

func main() {
	start := flag.String("start", "01:00:00:00", "timecode at the top of the file")
	rate := flag.String("rate", "auto", "auto, 23.976, 24, 25, 29.97ndf, 29.97df or 30")
	ch := flag.String("ltc", "right", "timecode channel: left or right")
	level := flag.Float64("level", -12, "timecode level in dBFS")
	out := flag.String("out", "", "output folder (default: beside the source)")
	read := flag.Bool("read", false, "only report what's in the file")
	flag.Parse()
	bad := false
	for _, p := range flag.Args() {
		if err := one(p, *start, *rate, *ch, *level, *out, *read); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
			bad = true
		}
	}
	if bad || flag.NArg() == 0 {
		os.Exit(1)
	}
}

func one(p, start, rate, ch string, level float64, out string, read bool) error {
	s, err := core.Load(p)
	if err != nil {
		return err
	}
	fmt.Printf("%s: %d ch, %d Hz, %.3f s, video %.3f fps (tc track %v, drop %v)\n", p, s.Channels, s.InRate, s.Seconds(), s.VideoFPS, s.HasVideoTC, s.VideoDrop)
	for _, n := range s.Notes {
		fmt.Println("  note:", n)
	}
	if f := s.LTC; f != nil {
		fmt.Printf("  has timecode on ch %d: starts %s at %s, %d frames, %d breaks\n", s.LTCChannel+1, f.Rate.Format(f.Start), f.Rate.Label, f.Frames, f.Breaks)
	}
	if read {
		return nil
	}
	o := core.Options{LTCRight: ch != "left", LevelDB: level, OutDir: out}
	if o.Start, err = core.ParseTC(start); err != nil {
		return err
	}
	ok := false
	if rate == "auto" {
		o.Rate, _, ok = core.RateForVideo(s.VideoFPS, s.VideoDrop)
	}
	for _, r := range core.Rates {
		if strings.EqualFold(strings.ReplaceAll(r.Label, " ", ""), rate) {
			o.Rate, ok = r, true
		}
	}
	if !ok {
		return fmt.Errorf("say which frame rate with -rate")
	}
	r, err := core.Export(s, o)
	if err != nil {
		return err
	}
	fmt.Printf("  wrote %s\n  checked: %s to %s, %d frames\n", r.Path, o.Rate.Format(r.First), o.Rate.Format(r.Last), r.Frames)
	return nil
}
