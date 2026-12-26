package camsim

import (
	"bytes"
	"image"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"testing"
)

// Each table of codes must be one that can be read back: no code starts
// another. (The first three also leave no gaps worth noting.)
func TestCodesArePrefixFree(t *testing.T) {
	check := func(name string, lens, codes []int) {
		for i, a := range lens {
			for j, b := range lens {
				if i != j && a > 0 && b >= a && codes[j]>>(b-a) == codes[i] {
					t.Errorf("%s: code %d starts code %d", name, i, j)
				}
			}
		}
	}
	check("chroma token", tokenLenDC, tokenBitsDC)
	for i := range tokenLen {
		check("token", tokenLen[i], tokenBits[i])
	}
	for i := range zerosLen {
		check("zeros", zerosLen[i], zerosBits[i])
	}
	for i := range zerosLenDC {
		check("chroma zeros", zerosLenDC[i], zerosBitsDC[i])
	}
	for i := range runLen {
		check("run", runLen[i], runBits[i])
	}
}

// What ffmpeg decodes must be, to the bit, what the encoder thinks decoders
// show, on noise that uses every code as well as on calm pictures.
func TestDecodesTheSame(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	for _, qp := range []int{4, 16, 30, 44} {
		const w, h, n = 176, 104, 12
		e := newEncoder(w, h, qp)
		p := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
		rnd := rand.New(rand.NewPCG(1, uint64(qp)))
		var stream, want bytes.Buffer
		stream.Write(append([]byte{0, 0, 0, 1}, e.sps...))
		stream.Write(append([]byte{0, 0, 0, 1}, e.pps...))
		for f := range n {
			for y := range h {
				for x := range w {
					if f > 0 && (x/40+y/24+f)%3 != 0 {
						continue // stays as it was
					}
					noise := rnd.IntN(1 + 40*(x/40))
					p.Y[y*p.YStride+x] = byte(min(max(128+int(90*math.Sin(float64(x*f+y)/20))+noise-noise/2, 0), 255))
					p.Cb[y/2*p.CStride+x/2] = byte(100 + noise/3)
					p.Cr[y/2*p.CStride+x/2] = byte(90 + x/3)
				}
			}
			stream.Write(append([]byte{0, 0, 0, 1}, e.encode(p, f%8 == 0)...))
			for c, size := range [3][2]int{{w, h}, {w / 2, h / 2}, {w / 2, h / 2}} {
				for y := range size[1] {
					want.Write(e.rec[c][y*e.step[c]:][:size[0]])
				}
			}
		}
		cmd := exec.Command(ffmpeg, "-v", "warning", "-f", "h264", "-i", "-", "-f", "rawvideo", "-pix_fmt", "yuvj420p", "-")
		cmd.Stdin = &stream
		cmd.Stderr = os.Stderr
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(out)
		if err := cmd.Wait(); err != nil || !bytes.Equal(got, want.Bytes()) {
			t.Errorf("quality %d: %v, decoded %d bytes of %d, or they differ", qp, err, len(got), want.Len())
		}
	}
}
