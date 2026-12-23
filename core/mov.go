package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
)

var errNeedsFFmpeg = errors.New("compressed audio")

type movInfo struct {
	ch      [][]float32
	sr      int
	fps     float64
	seconds float64 // video length
	hasTC   bool
	drop    bool
	codec   string
}

type atom struct {
	kind string
	b    []byte
}

func atoms(b []byte) (out []atom) {
	for len(b) >= 8 {
		n, h := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		if n == 1 && len(b) >= 16 {
			n, h = binary.BigEndian.Uint64(b[8:]), 16
		} else if n == 0 {
			n = uint64(len(b))
		}
		if n < h || n > uint64(len(b)) {
			return
		}
		out = append(out, atom{string(b[4:8]), b[h:n]})
		b = b[n:]
	}
	return
}

func find(b []byte, path ...string) []byte {
	for _, p := range path {
		var hit []byte
		for _, a := range atoms(b) {
			if a.kind == p {
				hit = a.b
				break
			}
		}
		if hit == nil {
			return nil
		}
		b = hit
	}
	return b
}

type track struct {
	kind     string
	scale    float64
	stsd     []byte // first sample description
	stbl     []byte
	lead     float64 // seconds of silence before the media starts
	skip     float64 // seconds trimmed off the head of the media
	keep     float64 // seconds kept, 0 = all
	units    int64   // total samples (frames)
	duration float64
}

func parseTrack(t []byte, movieScale float64) (tr track, ok bool) {
	be := binary.BigEndian
	hd, md, st := find(t, "mdia", "hdlr"), find(t, "mdia", "mdhd"), find(t, "mdia", "minf", "stbl")
	if len(hd) < 12 || len(md) < 24 || st == nil {
		return
	}
	tr.kind, tr.stbl = string(hd[8:12]), st
	if md[0] == 1 {
		tr.scale = float64(be.Uint32(md[20:]))
	} else {
		tr.scale = float64(be.Uint32(md[12:]))
	}
	sd := find(st, "stsd")
	if len(sd) < 16 || tr.scale == 0 {
		return
	}
	n := int(be.Uint32(sd[8:]))
	if n < 16 || n > len(sd)-8 {
		return
	}
	tr.stsd = sd[8 : 8+n]
	if tt := find(st, "stts"); len(tt) >= 8 {
		ticks := 0.0
		for i, k := 8, int(be.Uint32(tt[4:])); k > 0 && i+8 <= len(tt); i, k = i+8, k-1 {
			c, d := int64(be.Uint32(tt[i:])), int64(be.Uint32(tt[i+4:]))
			tr.units += c
			ticks += float64(c * d)
		}
		tr.duration = ticks / tr.scale
	}
	if el := find(t, "edts", "elst"); len(el) >= 8 && movieScale > 0 {
		sz := 12
		if el[0] == 1 {
			sz = 20
		}
		for i, k := 8, int(be.Uint32(el[4:])); k > 0 && i+sz <= len(el); i, k = i+sz, k-1 {
			var d, m int64
			if sz == 20 {
				d, m = int64(be.Uint64(el[i:])), int64(be.Uint64(el[i+8:]))
			} else {
				d, m = int64(be.Uint32(el[i:])), int64(int32(be.Uint32(el[i+4:])))
			}
			if m < 0 {
				tr.lead += float64(d) / movieScale
				continue
			}
			tr.skip, tr.keep = float64(m)/tr.scale, float64(d)/movieScale
			break
		}
	}
	return tr, true
}

// audioFormat works out the PCM layout from a sound sample description.
func audioFormat(sd []byte) (p pcm, nch, sr int, codec string, err error) {
	be := binary.BigEndian
	codec = string(sd[4:8])
	if len(sd) < 36 {
		return p, 0, 0, codec, errors.New("the audio track header is damaged")
	}
	ver := be.Uint16(sd[16:])
	nch, sr = int(be.Uint16(sd[24:])), int(be.Uint32(sd[32:])>>16)
	bits, ext := int(be.Uint16(sd[26:])), 36
	if ver == 1 {
		ext = 52
	}
	flags := uint32(0)
	if ver == 2 && len(sd) >= 72 {
		sr, nch = int(math.Round(math.Float64frombits(be.Uint64(sd[40:])))), int(be.Uint32(sd[48:]))
		bits, flags = int(be.Uint32(sd[56:])), be.Uint32(sd[60:])
		ext = 72
	}
	little := false
	if len(sd) > ext {
		en := find(sd[ext:], "wave", "enda")
		if en == nil {
			en = find(sd[ext:], "enda")
		}
		little = len(en) >= 2 && en[1] == 1
	}
	switch codec {
	case "sowt":
		p = pcm{bytes: max(bits/8, 1)}
	case "twos":
		p = pcm{bytes: max(bits/8, 1), big: true}
	case "in24":
		p = pcm{bytes: 3, big: !little}
	case "in32":
		p = pcm{bytes: 4, big: !little}
	case "fl32":
		p = pcm{bytes: 4, float: true, big: !little}
	case "fl64":
		p = pcm{bytes: 8, float: true, big: !little}
	case "raw ":
		p = pcm{bytes: 1, u8: true}
	case "lpcm":
		p = pcm{bytes: bits / 8, float: flags&1 != 0, big: flags&2 != 0}
	case "ipcm", "fpcm":
		c := []byte(nil)
		if len(sd) > ext {
			c = find(sd[ext:], "pcmC")
		}
		if len(c) < 6 {
			return p, nch, sr, codec, errNeedsFFmpeg
		}
		p = pcm{bytes: int(c[5]) / 8, float: codec == "fpcm", big: c[4]&1 == 0}
	default:
		return p, nch, sr, codec, errNeedsFFmpeg
	}
	if nch < 1 || nch > 256 || sr < 8000 || p.bytes < 1 || p.bytes > 8 {
		err = errNeedsFFmpeg
	}
	return
}

func (tr track) read(f *os.File, p pcm, nch int) ([][]float32, error) {
	be := binary.BigEndian
	sc, co := find(tr.stbl, "stsc"), find(tr.stbl, "stco")
	wide := false
	if co == nil {
		co, wide = find(tr.stbl, "co64"), true
	}
	if len(sc) < 20 || len(co) < 8 {
		return make([][]float32, nch), nil
	}
	n, w := int(be.Uint32(co[4:])), 4
	if wide {
		w = 8
	}
	if len(co) < 8+n*w {
		return nil, errors.New("the audio track index is damaged")
	}
	entries := min(int(be.Uint32(sc[4:])), (len(sc)-8)/12)
	per := func(i int) (first, count int) {
		return int(be.Uint32(sc[8+12*i:])), int(be.Uint32(sc[12+12*i:]))
	}
	// Walk once to size the buffers, once to read.
	var ch [][]float32
	for pass := 0; pass < 2; pass++ {
		at, e := 0, 0
		for c := 0; c < n; c++ {
			for e+1 < entries {
				if first, _ := per(e + 1); first > c+1 {
					break
				}
				e++
			}
			_, k := per(e)
			if pass == 1 {
				k = min(k, len(ch[0])-at)
				off := int64(0)
				if wide {
					off = int64(be.Uint64(co[8+8*c:]))
				} else {
					off = int64(be.Uint32(co[8+4*c:]))
				}
				if err := readFrames(f, off, k, at, ch, p); err != nil {
					return nil, err
				}
			}
			at += k
		}
		if pass == 0 {
			st, err := f.Stat()
			if err != nil {
				return nil, err
			}
			if int64(at)*int64(nch*p.bytes) > st.Size() {
				return nil, errors.New("the file ends early; is it still rendering or copying?")
			}
			ch = make([][]float32, nch)
			for i := range ch {
				ch[i] = make([]float32, at)
			}
		}
	}
	return ch, nil
}

func readMOV(path string) (m movInfo, err error) {
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return m, err
	}
	be := binary.BigEndian
	var moov []byte
	for pos := int64(0); moov == nil; {
		h := make([]byte, 16)
		k, _ := f.ReadAt(h, pos)
		if k < 8 {
			return m, errors.New("this video isn't finished or is damaged (no index found)")
		}
		size, hs := int64(be.Uint32(h)), int64(8)
		if size == 1 && k == 16 {
			size, hs = int64(be.Uint64(h[8:])), 16
		} else if size == 0 {
			size = st.Size() - pos
		}
		if size < hs || pos+size > st.Size() {
			return m, errors.New("this video isn't finished or is damaged (it ends early)")
		}
		if string(h[4:8]) == "moov" {
			moov = make([]byte, size-hs)
			if _, err = f.ReadAt(moov, pos+hs); err != nil {
				return m, err
			}
		}
		pos += size
	}
	mscale := 0.0
	if mv := find(moov, "mvhd"); len(mv) >= 24 {
		if mv[0] == 1 {
			mscale = float64(be.Uint32(mv[20:]))
		} else {
			mscale = float64(be.Uint32(mv[12:]))
		}
	}
	for _, a := range atoms(moov) {
		if a.kind != "trak" {
			continue
		}
		t, ok := parseTrack(a.b, mscale)
		if !ok {
			continue
		}
		switch t.kind {
		case "vide":
			if m.fps == 0 && t.units > 0 && t.duration > 0 {
				m.fps, m.seconds = float64(t.units)/t.duration, t.duration
				if t.keep > 0 {
					m.seconds = t.lead + t.keep
				}
			}
		case "tmcd":
			if len(t.stsd) >= 34 {
				m.hasTC, m.drop = true, be.Uint32(t.stsd[20:])&1 == 1
			}
		case "soun":
			p, nch, sr, codec, e := audioFormat(t.stsd)
			m.codec = codec
			if e != nil {
				err = e
				continue
			}
			ch, e := t.read(f, p, nch)
			if e != nil {
				return m, e
			}
			lead, skip := int(math.Round(t.lead*float64(sr))), int(math.Round(t.skip*float64(sr)))
			for i, x := range ch {
				x = x[min(skip, len(x)):]
				if k := int(math.Round(t.keep * float64(sr))); k > 0 && k < len(x) {
					x = x[:k]
				}
				if lead > 0 {
					x = append(make([]float32, lead), x...)
				}
				ch[i] = x
			}
			if m.sr == 0 {
				m.sr = sr
			} else if sr != m.sr {
				return m, fmt.Errorf("the audio tracks have different sample rates (%d and %d)", m.sr, sr)
			}
			m.ch = append(m.ch, ch...)
		}
	}
	return m, err
}
