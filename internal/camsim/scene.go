package camsim

import (
	"image"
	"math"
	"sort"
	"time"

	"github.com/K0I05/signalsmesh/internal/dmssim"
)

// The camera stands 12 m above the ground beside a road that runs from
// south to north. Everything in view is drawn from where it stands, so that
// moving the camera changes the picture the way it would outdoors.
const (
	poleHeight = 12.0
	wideView   = 62.0 // degrees across, without zoom
)

type color struct{ y, cb, cr byte }

func rgb(r, g, b float64) color {
	clip := func(v float64) byte { return byte(min(max(v+0.5, 0), 255)) }
	return color{clip(0.299*r + 0.587*g + 0.114*b), clip(128 - 0.168736*r - 0.331264*g + 0.5*b), clip(128 + 0.5*r - 0.418688*g - 0.081312*b)}
}

// view draws in directions: degrees clockwise from north, and up.
type view struct {
	img           *image.YCbCr
	w, h          int
	pan, tilt     float64
	scale         float64 // pixels per degree
	crossings     []float64
	points, inner [][2]float64
}

func (v *view) place(az, el float64) [2]float64 {
	d := math.Mod(az-v.pan+540, 360) - 180
	return [2]float64{float64(v.w)/2 + d*v.scale, float64(v.h)/2 - (el-v.tilt)*v.scale}
}

// ground is the direction of a point some metres east and north of the
// pole, and up from the ground.
func ground(x, y, up float64) (az, el float64) {
	return math.Atan2(x, y) * 180 / math.Pi, math.Atan2(up-poleHeight, math.Hypot(x, y)) * 180 / math.Pi
}

func (v *view) span(y, x0, x1 int, c color) {
	x0, x1 = max(x0, 0), min(x1, v.w)
	if y < 0 || y >= v.h || x0 >= x1 {
		return
	}
	row := v.img.Y[y*v.img.YStride:]
	for x := x0; x < x1; x++ {
		row[x] = c.y
	}
	if y%2 == 0 {
		cb, cr := v.img.Cb[y/2*v.img.CStride:], v.img.Cr[y/2*v.img.CStride:]
		for x := (x0 + 1) / 2; x < (x1+1)/2; x++ {
			cb[x], cr[x] = c.cb, c.cr
		}
	}
}

func (v *view) rect(x0, y0, x1, y1 float64, c color) {
	for y := max(int(math.Round(y0)), 0); y < min(int(math.Round(y1)), v.h); y++ {
		v.span(y, int(math.Round(x0)), int(math.Round(x1)), c)
	}
}

func (v *view) polygon(pts [][2]float64, c color) {
	low, high := math.Inf(1), math.Inf(-1)
	for _, p := range pts {
		low, high = min(low, p[1]), max(high, p[1])
	}
	for y := max(int(low), 0); y <= min(int(high), v.h-1); y++ {
		at := float64(y) + 0.5
		v.crossings = v.crossings[:0]
		for i, p := range pts {
			q := pts[(i+1)%len(pts)]
			if (p[1] <= at) != (q[1] <= at) {
				v.crossings = append(v.crossings, p[0]+(at-p[1])*(q[0]-p[0])/(q[1]-p[1]))
			}
		}
		sort.Float64s(v.crossings)
		for i := 0; i+1 < len(v.crossings); i += 2 {
			v.span(y, int(math.Round(max(v.crossings[i], -1))), int(math.Round(min(v.crossings[i+1], float64(v.w)))), c)
		}
	}
}

// strip draws a band of ground between x0 and x1 metres east, from y0 to y1
// metres north. The part of it behind the camera's back would wrap around
// the picture, so it is drawn in short pieces and those are left out.
func (v *view) strip(x0, x1, y0, y1 float64, c color) {
	for y := y0; y < y1; {
		step := max(1, math.Hypot(x0, y)/12)
		next := min(y+step, y1)
		pts := v.points[:0]
		seen := true
		for _, g := range [4][2]float64{{x0, y}, {x1, y}, {x1, next}, {x0, next}} {
			az, el := ground(g[0], g[1], 0)
			pts = append(pts, v.place(az, el))
			seen = seen && math.Abs(math.Mod(az-v.pan+540, 360)-180) < 120
		}
		if v.points = pts; seen {
			v.polygon(pts, c)
		}
		y = next
	}
}

var letters = dmssim.Letters()

func textWidth(s string, size float64) float64 { return float64(len([]rune(s)))*6*size - size }

func (v *view) text(s string, x, y, size float64, c color) {
	for _, r := range s {
		for row, bits := range letters[r] {
			for col := range 5 {
				if bits&(16>>col) != 0 {
					v.rect(x+float64(col)*size, y+float64(row)*size, x+float64(col+1)*size, y+float64(row+1)*size, c)
				}
			}
		}
		x += 6 * size
	}
}

type building struct {
	az, dist, width, height float64
	wall                    color
	name                    string
}

var buildings = []building{
	{az: 232, dist: 210, width: 60, height: 34, wall: rgb(150, 120, 105)},
	{az: 250, dist: 160, width: 44, height: 22, wall: rgb(178, 170, 150), name: "DEPOT"},
	{az: 274, dist: 260, width: 90, height: 48, wall: rgb(120, 132, 148)},
	{az: 296, dist: 190, width: 40, height: 28, wall: rgb(170, 140, 110), name: "HOTEL"},
	{az: 318, dist: 300, width: 70, height: 62, wall: rgb(140, 150, 160)},
	{az: 52, dist: 180, width: 50, height: 16, wall: rgb(190, 184, 170), name: "FUEL"},
	{az: 84, dist: 240, width: 110, height: 14, wall: rgb(160, 168, 172)},
	{az: 122, dist: 200, width: 48, height: 26, wall: rgb(168, 128, 112)},
}

var paints = []color{rgb(196, 40, 34), rgb(240, 240, 238), rgb(40, 60, 120), rgb(26, 28, 30), rgb(150, 155, 160), rgb(228, 170, 40), rgb(60, 110, 70)}

// draw draws what the camera sees at a time.
func (v *view) draw(now time.Time) {
	horizon := v.place(0, 0)[1]
	for y := range v.h {
		up := (horizon - float64(y)) / v.scale
		c := rgb(104, 122, 84)
		if up > 0 {
			f := min(up/40, 1)
			c = rgb(200-110*f, 216-70*f, 232-22*f)
		}
		v.span(y, 0, v.w, c)
	}
	// Hills.
	for x := range v.w {
		az := (v.pan + (float64(x)-float64(v.w)/2)/v.scale) * math.Pi / 180
		top := 1.6 + 0.9*math.Sin(3*az+1) + 0.5*math.Sin(7*az) + 0.2*math.Sin(19*az+2)
		v.rect(float64(x), horizon-top*v.scale, float64(x+1), horizon, rgb(118, 138, 128))
	}
	for i, b := range buildings {
		half := math.Atan2(b.width/2, b.dist) * 180 / math.Pi
		base, top := math.Atan2(-poleHeight, b.dist)*180/math.Pi, math.Atan2(b.height-poleHeight, b.dist)*180/math.Pi
		p, q := v.place(b.az-half, top), v.place(b.az+half, base)
		if q[0] < p[0] || q[0] < 0 || p[0] > float64(v.w) {
			continue
		}
		v.rect(p[0], p[1], q[0], q[1], b.wall)
		m := (q[0] - p[0]) / b.width // pixels per metre
		for fy := 4.0; fy < b.height-3; fy += 4 {
			for fx := 2.0; fx < b.width-3; fx += 4 {
				glass := rgb(66, 82, 100)
				if (int(fx)*7+int(fy)*13+i*5)%11 < 3 {
					glass = rgb(236, 214, 150)
				}
				v.rect(p[0]+fx*m, q[1]-(fy+2.2)*m, p[0]+(fx+2)*m, q[1]-fy*m, glass)
			}
		}
		if b.name != "" {
			size := 0.5 * m
			wide := textWidth(b.name, size)
			x, y := (p[0]+q[0]-wide)/2, p[1]-9*size
			v.rect(x-size, y-size, x+wide+size, y+8*size, rgb(24, 40, 66))
			v.text(b.name, x, y, size, rgb(250, 250, 250))
		}
	}
	v.strip(8, 34, -900, 900, rgb(94, 96, 98))
	v.strip(20, 22, -900, 900, rgb(120, 134, 96))
	white := rgb(236, 236, 230)
	for _, x := range []float64{9, 19.4, 22.4, 33} {
		v.strip(x, x+0.2, -400, 400, white)
	}
	for y := -160.0; y < 160; y += 12 {
		v.strip(14.2, 14.4, y, y+4, white)
		v.strip(27.8, 28, y, y+4, white)
	}
	// Traffic keeps right: northbound in the far lanes.
	type car struct {
		x, y, dir, long, high, wide, dist float64
		paint                             color
	}
	t := float64(now.UnixMilli()) / 1000
	var cars []car
	for i := range 40 {
		lane := i % 4
		x := []float64{11.6, 16.8, 25.2, 30.4}[lane]
		dir, speed := 1.0, []float64{22, 28, 29, 23}[lane]
		if lane < 2 {
			dir = -1
		}
		at := math.Mod(float64(i/4)*121+float64(i*37%60)+speed*t, 1200) - 600
		c := car{x: x, y: at * dir, dir: dir, long: 4.6, high: 1.5, wide: 1.8, paint: paints[i*5%len(paints)]}
		if i%7 == 3 {
			c.long, c.high, c.wide = 14, 3.8, 2.5
		}
		c.dist = math.Hypot(c.x, c.y)
		cars = append(cars, c)
	}
	sort.Slice(cars, func(i, j int) bool { return cars[i].dist > cars[j].dist })
	for _, c := range cars {
		face := func(x0, y0, x1, y1, low, high float64, paint color) {
			pts := v.inner[:0]
			for _, g := range [4][3]float64{{x0, y0, low}, {x1, y1, low}, {x1, y1, high}, {x0, y0, high}} {
				az, el := ground(g[0], g[1], g[2])
				if math.Abs(math.Mod(az-v.pan+540, 360)-180) > 120 {
					return
				}
				pts = append(pts, v.place(az, el))
			}
			v.inner = pts
			v.polygon(pts, paint)
		}
		near, back := c.x-c.wide/2, c.y-c.long/2 // the side and end that face the camera
		if c.y < 0 {
			back = c.y + c.long/2
		}
		dark := c.paint
		dark.y = byte(float64(dark.y) * 0.72)
		roof := c.paint
		roof.y = byte(min(float64(roof.y)*1.12+12, 255))
		face(near, back, near+c.wide, back, 0.3, c.high, dark)
		face(near, c.y-c.long/2, near, c.y+c.long/2, 0.3, c.high, c.paint)
		if c.long < 6 {
			face(near, c.y-c.long/4, near, c.y+c.long/3, 0.9, c.high-0.15, rgb(50, 60, 72))
		}
		// The roof, seen from above.
		pts := v.points[:0]
		for _, g := range [4][2]float64{{near, c.y - c.long/2}, {near + c.wide, c.y - c.long/2}, {near + c.wide, c.y + c.long/2}, {near, c.y + c.long/2}} {
			az, el := ground(g[0], g[1], c.high)
			if math.Abs(math.Mod(az-v.pan+540, 360)-180) > 120 {
				pts = nil
				break
			}
			pts = append(pts, v.place(az, el))
		}
		if pts != nil {
			v.points = pts
			v.polygon(pts, roof)
		}
	}
	// A sign over the road to the north, and marks for the directions.
	az0, el0 := ground(8, 150, 9)
	az1, el1 := ground(34, 150, 5.6)
	if p, q := v.place(az0, el0), v.place(az1, el1); p[0] < q[0] {
		m := (q[0] - p[0]) / 26
		_, foot := ground(8, 150, 0)
		bottom := v.place(az0, foot)[1]
		v.rect(p[0], p[1], p[0]+0.5*m, bottom, rgb(120, 124, 128))
		v.rect(q[0]-0.5*m, p[1], q[0], bottom, rgb(120, 124, 128))
		v.rect(p[0]+2*m, p[1], q[0]-2*m, q[1], rgb(20, 104, 66))
		s := "EXIT 12 NORTH"
		size := (q[0] - p[0] - 6*m) / (float64(len(s)) * 6)
		v.text(s, p[0]+3*m, (p[1]+q[1])/2-3.5*size, size, rgb(250, 250, 250))
	}
}

// overlay writes the name, time and position on the picture, as cameras do.
func (v *view) overlay(name, position string, now time.Time) {
	size := float64(max(v.h/240, 1))
	write := func(s string, x, y float64) {
		v.rect(x-2*size, y-2*size, x+textWidth(s, size)+2*size, y+9*size, rgb(18, 22, 26))
		v.text(s, x, y, size, rgb(248, 248, 240))
	}
	stamp := now.Format("2006-01-02 15:04:05") + "." + string('0'+byte(now.Nanosecond()/1e8))
	write(name, 6*size, 6*size)
	write(stamp, float64(v.w)-textWidth(stamp, size)-6*size, 6*size)
	if position != "" {
		write(position, 6*size, float64(v.h)-14*size)
	}
}
