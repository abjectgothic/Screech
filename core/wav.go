package core

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

type pcm struct {
	bytes int
	float bool
	big   bool
	u8    bool
}

func (p pcm) at(b []byte) float32 {
	var u uint64
	for i := 0; i < p.bytes; i++ {
		if p.big {
			u = u<<8 | uint64(b[i])
		} else {
			u |= uint64(b[i]) << (8 * i)
		}
	}
	switch {
	case p.float && p.bytes == 4:
		return math.Float32frombits(uint32(u))
	case p.float:
		return float32(math.Float64frombits(u))
	case p.u8:
		return float32(int(u)-128) / 128
	}
	sh := 64 - 8*p.bytes
	return float32(float64(int64(u<<sh)>>sh) / float64(uint64(1)<<(8*p.bytes-1)))
}

// readWAV handles RIFF, RF64 and BW64 in any common PCM or float format.
func readWAV(path string) (ch [][]float32, sr int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	h := make([]byte, 12)
	if _, err = io.ReadFull(f, h); err != nil || string(h[8:]) != "WAVE" {
		return nil, 0, errors.New("this isn't a readable WAV file")
	}
	le := binary.LittleEndian
	var fmtc pcm
	nch, big := 0, int64(0)
	pos := int64(12)
	for {
		hd := make([]byte, 8)
		if _, err = f.ReadAt(hd, pos); err != nil {
			return nil, 0, errors.New("this WAV has no audio data in it")
		}
		size := int64(le.Uint32(hd[4:]))
		body := pos + 8
		switch string(hd[:4]) {
		case "ds64":
			b := make([]byte, 16)
			if _, err = f.ReadAt(b, body); err != nil {
				return nil, 0, err
			}
			big = int64(le.Uint64(b[8:]))
		case "fmt ":
			if size < 16 || size > 4096 {
				return nil, 0, errors.New("this WAV's header is damaged")
			}
			b := make([]byte, size)
			if _, err = f.ReadAt(b, body); err != nil {
				return nil, 0, err
			}
			tag := le.Uint16(b)
			if tag == 0xFFFE && size >= 26 {
				tag = le.Uint16(b[24:])
			}
			nch, sr = int(le.Uint16(b[2:])), int(le.Uint32(b[4:]))
			bits := int(le.Uint16(b[14:]))
			fmtc = pcm{bytes: (bits + 7) / 8, float: tag == 3, u8: bits == 8}
			if tag != 1 && tag != 3 {
				return nil, 0, fmt.Errorf("this WAV is compressed (format %d); export it as PCM", tag)
			}
			if nch < 1 || nch > 256 || sr < 8000 || fmtc.bytes < 1 || fmtc.bytes > 8 || (fmtc.float && fmtc.bytes < 4) {
				return nil, 0, errors.New("this WAV has an unusual format I can't read")
			}
		case "data":
			if nch == 0 {
				return nil, 0, errors.New("this WAV's header is damaged")
			}
			if size == 0xFFFFFFFF && big > 0 {
				size = big
			}
			size = min(size, st.Size()-body)
			ch = make([][]float32, nch)
			fb := int64(nch * fmtc.bytes)
			n := size / fb
			for c := range ch {
				ch[c] = make([]float32, n)
			}
			err = readFrames(f, body, int(n), 0, ch, fmtc)
			return ch, sr, err
		}
		pos = body + size + size&1
	}
}

// readFrames decodes n interleaved frames at file offset off into ch[..][at:].
func readFrames(f io.ReaderAt, off int64, n, at int, ch [][]float32, p pcm) error {
	fb := len(ch) * p.bytes
	const block = 1 << 15
	buf := make([]byte, min(n, block)*fb)
	for n > 0 {
		k := min(n, block)
		if _, err := f.ReadAt(buf[:k*fb], off); err != nil {
			return fmt.Errorf("the file ends early; is it still rendering or copying? (%w)", err)
		}
		for i := 0; i < k; i++ {
			for c := range ch {
				ch[c][at+i] = p.at(buf[i*fb+c*p.bytes:])
			}
		}
		n, at, off = n-k, at+k, off+int64(k*fb)
	}
	return nil
}

// writeWAV writes 24-bit PCM.
func writeWAV(path string, ch [][]float32, sr int) (err error) {
	n, nch := len(ch[0]), len(ch)
	size := int64(n) * int64(nch) * 3
	if size > math.MaxUint32-100 {
		return errors.New("that's over the 4 GB limit for a WAV file")
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
	}()
	w := bufio.NewWriterSize(f, 1<<18)
	le := binary.LittleEndian
	h := []byte("RIFF----WAVEfmt ")
	le.PutUint32(h[4:], uint32(36+size+size&1))
	h = le.AppendUint32(h, 16)
	h = le.AppendUint16(h, 1)
	h = le.AppendUint16(h, uint16(nch))
	h = le.AppendUint32(h, uint32(sr))
	h = le.AppendUint32(h, uint32(sr*nch*3))
	h = le.AppendUint16(h, uint16(nch*3))
	h = le.AppendUint16(h, 24)
	h = append(h, "data"...)
	h = le.AppendUint32(h, uint32(size))
	w.Write(h)
	for i := 0; i < n; i++ {
		for c := range ch {
			v := int32(math.Round(max(-8388608, min(8388607, float64(ch[c][i])*8388608))))
			w.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16)})
		}
	}
	if size&1 == 1 {
		w.WriteByte(0)
	}
	return w.Flush()
}
