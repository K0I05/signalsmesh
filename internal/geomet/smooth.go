package geomet

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
)

// Maps show the radar smoothly. Its dots are about 1 km wide and look like
// blocks when a map is close, so a tile is read as numbers, evened out over
// the width of a dot and drawn anew. That is for the eye only: it does not
// make the radar see finer, and warnings go by the dots.

// smoothing is how far a dot is spread, in km: enough to hide its corners.
const smoothing = 0.75

// spreadFor returns that in pixels at a zoom of tiles of 512, the same for
// all tiles of a zoom so that they fit together.
func spreadFor(z int) float64 {
	const around = 40075.0 * 0.64 // km, where most of the radars are
	return max(0.8, smoothing*TileSize*float64(int(1)<<z)/around)
}

// marginFor is how many pixels around a tile count for those inside it.
func marginFor(z int) int { return int(math.Ceil(3 * spreadFor(z))) }

var errColours = errors.New("the radar service uses colours that this version does not know")

// smoothTile draws a tile from a picture that has more pixels around it.
func smoothTile(p Picture, b []byte, z int) ([]byte, error) {
	more := marginFor(z)
	side := TileSize + 2*more
	if g, err := png.DecodeConfig(bytes.NewReader(b)); err != nil || g.Width != side || g.Height != side {
		return nil, errors.New("the radar service sends a picture that cannot be read")
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("the radar service sends a picture that cannot be read")
	}
	s := smoother{side: side, more: more, bell: bell(spreadFor(z)), out: image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))}
	if p == Kind {
		err = s.kinds(im)
	} else {
		err = s.rates(im, Scales[p])
	}
	if err != nil {
		return nil, err
	}
	var w bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&w, s.out); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type smoother struct {
	side, more int
	bell       []float32
	out        *image.NRGBA
}

// bell has the weights of the pixels from the middle of a spread outwards.
func bell(spread float64) []float32 {
	w := make([]float32, int(math.Ceil(3*spread))+1)
	sum := 0.0
	for i := range w {
		x := math.Exp(-float64(i*i) / (2 * spread * spread))
		w[i] = float32(x)
		sum += x
		if i > 0 {
			sum += x
		}
	}
	for i := range w {
		w[i] /= float32(sum)
	}
	return w
}

// each calls do with the colour of every pixel that has one, and reports
// whether there are any.
func (s smoother) each(im image.Image, do func(i int, q color.NRGBA) error) (bool, error) {
	some := false
	at := im.Bounds().Min
	for y := range s.side {
		for x := range s.side {
			q := color.NRGBAModel.Convert(im.At(at.X+x, at.Y+y)).(color.NRGBA)
			if q.A < 128 {
				continue
			}
			some = true
			if err := do(y*s.side+x, q); err != nil {
				return true, err
			}
		}
	}
	return some, nil
}

// spread evens a field out and returns what is inside the tile.
func (s smoother) spread(f []float32) []float32 {
	// Along the rows, then down the columns.
	half := make([]float32, s.side*TileSize)
	for y := range s.side {
		row := f[y*s.side : (y+1)*s.side]
		for x := range TileSize {
			sum := row[x+s.more] * s.bell[0]
			for k := 1; k < len(s.bell); k++ {
				sum += (row[x+s.more-k] + row[x+s.more+k]) * s.bell[k]
			}
			half[y*TileSize+x] = sum
		}
	}
	out := make([]float32, TileSize*TileSize)
	for y := range TileSize {
		to := out[y*TileSize : (y+1)*TileSize]
		for k := -len(s.bell) + 1; k < len(s.bell); k++ {
			from, w := half[(y+s.more+k)*TileSize:], s.bell[max(k, -k)]
			for x := range to {
				to[x] += from[x] * w
			}
		}
	}
	return out
}

// rates draws how much falls. A rate counts by its place in the scale: 1 at
// the first step, 2 at the second, and 0 for nothing.
func (s smoother) rates(im image.Image, scale []Step) error {
	f := make([]float32, s.side*s.side)
	known := map[color.NRGBA]float32{}
	some, err := s.each(im, func(i int, q color.NRGBA) error {
		v, ok := known[q]
		if !ok {
			if v = placeOf(scale, q); v == 0 {
				return errColours
			}
			known[q] = v
		}
		f[i] = v
		return nil
	})
	if err != nil || !some {
		return err
	}
	for i, v := range s.spread(f) {
		s.set(i, shade(scale, v), v)
	}
	return nil
}

// set colours a pixel. What is nearly nothing fades out.
func (s smoother) set(i int, c color.NRGBA, much float32) {
	const from, full = 0.25, 0.9
	a := min(1, (much-from)/(full-from))
	if a <= 0 {
		return
	}
	c.A = uint8(255 * a)
	s.out.SetNRGBA(i%TileSize, i/TileSize, c)
}

// shade returns the colour of a place in a scale, between those of its steps.
func shade(scale []Step, v float32) color.NRGBA {
	v = min(max(v-1, 0), float32(len(scale)-1))
	i := min(int(v), len(scale)-2)
	a, b, t := scale[i].Color, scale[i+1].Color, v-float32(i)
	mix := func(a, b uint8) uint8 { return uint8(float32(a) + (float32(b)-float32(a))*t + 0.5) }
	return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: 255}
}

// placeOf is the way back: which place in a scale a colour stands for, or 0
// if it is not on it. Beyond the last step the colours go on getting darker,
// which counts as the last one.
func placeOf(scale []Step, q color.NRGBA) float32 {
	if end := scale[len(scale)-1].Color; int(q.G) <= int(end.G)+8 && q.R <= end.R && q.B <= end.B && q.B > q.R {
		return float32(len(scale))
	}
	best, off := 0.0, 8.0*8
	for i := range len(scale) - 1 {
		a, b := scale[i].Color, scale[i+1].Color
		d := [3]float64{float64(b.R) - float64(a.R), float64(b.G) - float64(a.G), float64(b.B) - float64(a.B)}
		e := [3]float64{float64(q.R) - float64(a.R), float64(q.G) - float64(a.G), float64(q.B) - float64(a.B)}
		t := min(1, max(0, (d[0]*e[0]+d[1]*e[1]+d[2]*e[2])/(d[0]*d[0]+d[1]*d[1]+d[2]*d[2])))
		away := 0.0
		for k := range d {
			away += (e[k] - t*d[k]) * (e[k] - t*d[k])
		}
		if away < off {
			best, off = float64(i+1)+t, away
		}
	}
	return float32(best)
}

// kinds draws what falls: at each place the kind that most of what is around
// it is, as strong as that is there. Freezing rain counts double, so that a
// few dots of it do not vanish among the others.
func (s smoother) kinds(im image.Image) error {
	var steps [Hail + 1][]Step
	for _, x := range Scales[Kind] {
		steps[int(x.From)] = append(steps[int(x.From)], x)
	}
	type share struct{ is, strong []float32 }
	var all [Hail + 1]share
	known := map[color.NRGBA][2]int{}
	some, err := s.each(im, func(i int, q color.NRGBA) error {
		k, ok := known[q]
		if !ok {
			n := int(stepOf(Scales[Kind], q))
			if n == 0 {
				return errColours
			}
			k[0] = int(Scales[Kind][n-1].From)
			for m := n - 1; m >= 0 && int(Scales[Kind][m].From) == k[0]; m-- {
				k[1]++
			}
			known[q] = k
		}
		x := &all[k[0]]
		if x.is == nil {
			x.is, x.strong = make([]float32, s.side*s.side), make([]float32, s.side*s.side)
		}
		x.is[i], x.strong[i] = 1, float32(k[1])
		return nil
	})
	if err != nil || !some {
		return err
	}
	for k := range all {
		if all[k].is != nil {
			all[k] = share{s.spread(all[k].is), s.spread(all[k].strong)}
		}
	}
	for i := range TileSize * TileSize {
		most, weight, sum := -1, float32(0), float32(0)
		for k, x := range all {
			if x.is == nil {
				continue
			}
			sum += x.is[i]
			w := x.is[i]
			if Fall(k) == FreezingRain {
				w *= 2
			}
			if most < 0 || w > weight {
				most, weight = k, w
			}
		}
		if x := all[most]; x.is[i] > 0 {
			c := steps[most][0].Color
			if len(steps[most]) > 1 {
				c = shade(steps[most], x.strong[i]/x.is[i])
			}
			s.set(i, c, sum)
		}
	}
	return nil
}
