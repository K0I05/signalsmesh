package geomet

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The weather radar of North America, 1 km fine, every 6 minutes, and where
// it goes in the next hour or so.

// Picture is what a radar picture shows.
type Picture string

// The pictures there are.
const (
	Rain Picture = "rain" // mm/h, as if all of it were rain
	Snow Picture = "snow" // cm/h, as if all of it were snow
	Kind Picture = "type" // which of the two it is; not for the time ahead
)

// RadarEvery is the time between two pictures.
const RadarEvery = 6 * time.Minute

// Frame is the time of a picture.
type Frame struct {
	Time time.Time
	// Run is when the projection that it is from began, zero for what the
	// radar saw.
	Run time.Time
}

// Radar tells which pictures there are.
type Radar struct {
	Oldest time.Time
	Newest time.Time // that the radar saw
	Typed  time.Time // the newest that tells rain from snow, which may come later
	Run    time.Time // of the newest projection
	Until  time.Time // how far that goes
}

// Has reports whether there is a picture for f.
func (r Radar) Has(f Frame) bool {
	if f.Time.Unix()%int64(RadarEvery/time.Second) != 0 {
		return false
	}
	if f.Run.IsZero() {
		return !f.Time.Before(r.Oldest) && !f.Time.After(r.Newest)
	}
	return f.Run.Equal(r.Run) && f.Time.After(r.Run) && !f.Time.After(r.Until)
}

// ErrNoFrame says that a picture is not there, or not any more.
var ErrNoFrame = errors.New("there is no radar picture for this time")

// fine is a style with colours between those of the steps, so that more can
// be read from it than the step.
type picture struct{ seen, ahead, style, fine string }

var pictures = map[Picture]picture{
	Rain: {"RADAR_1KM_RRAI", "Radar_1km_RainPrecipRate-Extrapolation", "Radar-Rain_Dis-14colors", "Radar-Rain_14colors"},
	Snow: {"RADAR_1KM_RSNO", "Radar_1km_SnowPrecipRate-Extrapolation", "Radar-Snow_Dis-14colors", "Radar-Snow_14colors"},
	Kind: {"Radar_1km_SfcPrecipType", "", "SfcPrecipType_Dis", "SfcPrecipType_Dis"},
}

// blind is the layer that covers where no radar sees.
const blind, blindStyle = "RADAR_COVERAGE_RRAI.INV", "Radar-Coverage_Inv-DarkGray"

// Step is a colour of a radar picture and what it stands for: the lower end
// of a rate, or a kind of what falls.
type Step struct {
	From  float64
	Color color.NRGBA
}

var shades = []color.NRGBA{{153, 204, 255, 255}, {0, 153, 255, 255}, {0, 255, 102, 255}, {0, 204, 0, 255}, {0, 153, 0, 255}, {0, 102, 0, 255},
	{255, 255, 0, 255}, {255, 204, 0, 255}, {255, 153, 0, 255}, {255, 102, 0, 255}, {255, 0, 0, 255}, {255, 2, 153, 255}, {153, 51, 204, 255}, {102, 0, 153, 255}}

func steps(from ...float64) []Step {
	out := make([]Step, len(from))
	for i, f := range from {
		out[i] = Step{f, shades[i]}
	}
	return out
}

// Fall is a kind of what falls.
type Fall int

// The kinds.
const (
	NoFall Fall = iota
	RainFall
	SnowFall
	MixedFall
	FreezingRain
	Hail
)

// Scales are the colours of the pictures.
var Scales = map[Picture][]Step{
	Rain: steps(0.1, 1, 2, 4, 8, 12, 16, 24, 32, 50, 64, 100, 125, 200),
	Snow: steps(0.1, 0.2, 0.3, 0.5, 0.75, 1, 1.5, 2, 3, 4, 5, 7.5, 10, 20),
	Kind: {
		{float64(RainFall), color.NRGBA{155, 254, 155, 255}}, {float64(RainFall), color.NRGBA{0, 204, 0, 255}}, {float64(RainFall), color.NRGBA{0, 128, 0, 255}},
		{float64(SnowFall), color.NRGBA{127, 224, 236, 255}}, {float64(SnowFall), color.NRGBA{71, 165, 241, 255}}, {float64(SnowFall), color.NRGBA{0, 0, 225, 255}},
		{float64(MixedFall), color.NRGBA{225, 190, 231, 255}}, {float64(MixedFall), color.NRGBA{196, 109, 211, 255}}, {float64(MixedFall), color.NRGBA{156, 39, 176, 255}},
		{float64(FreezingRain), color.NRGBA{255, 204, 201, 255}}, {float64(FreezingRain), color.NRGBA{255, 30, 13, 255}},
		{float64(Hail), color.NRGBA{255, 193, 7, 255}},
	},
}

// dimension is a list of times that a layer has.
type dimension struct{ newest, all string }

// dimensions reads which times a layer has.
func (c *Client) dimensions(ctx context.Context, layer string) (map[string]dimension, error) {
	b, _, err := c.get(ctx, url.Values{"SERVICE": {"WMS"}, "VERSION": {"1.3.0"}, "REQUEST": {"GetCapabilities"}, "LAYER": {layer}}, 4<<20)
	if err != nil {
		return nil, err
	}
	out := map[string]dimension{}
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		t, err := d.Token()
		if err != nil {
			return out, nil // the end, or what came before it is enough
		}
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local != "Dimension" {
			continue
		}
		var name string
		var x dimension
		for _, a := range e.Attr {
			switch a.Name.Local {
			case "name":
				name = a.Value
			case "default":
				x.newest = a.Value
			}
		}
		if d.DecodeElement(&x.all, &e) == nil {
			out[name] = x
		}
	}
}

// span reads "from/until/step".
func (d dimension) span() (from, until time.Time, ok bool) {
	part := strings.Split(strings.TrimSpace(d.all), "/")
	if len(part) != 3 {
		return from, until, false
	}
	from, err := time.Parse(time.RFC3339, part[0])
	until, err2 := time.Parse(time.RFC3339, part[1])
	return from.UTC(), until.UTC(), err == nil && err2 == nil && !until.Before(from) && part[2] == "PT6M"
}

// RadarRequests is how many requests Radar makes.
const RadarRequests = 3

// Radar returns which pictures there are now.
func (c *Client) Radar(ctx context.Context) (Radar, error) {
	seen, err := c.dimensions(ctx, pictures[Rain].seen)
	if err != nil {
		return Radar{}, err
	}
	ahead, err := c.dimensions(ctx, pictures[Rain].ahead)
	if err != nil {
		return Radar{}, err
	}
	typed, err := c.dimensions(ctx, pictures[Kind].seen)
	if err != nil {
		return Radar{}, err
	}
	var r Radar
	var ok bool
	if r.Oldest, r.Newest, ok = seen["time"].span(); !ok {
		return Radar{}, errors.New("the radar service does not say which pictures it has")
	}
	if _, until, ok := typed["time"].span(); ok {
		r.Typed = until
	}
	// Without a projection there is still what the radar saw.
	if run, err := time.Parse(time.RFC3339, ahead["reference_time"].newest); err == nil {
		if _, until, ok := ahead["time"].span(); ok && until.After(run) {
			r.Run, r.Until = run.UTC(), until
		}
	}
	return r, nil
}

func (c *Client) radarMap(ctx context.Context, layer, style, crs, bbox string, w, h int, f Frame, most int64) ([]byte, error) {
	q := url.Values{"SERVICE": {"WMS"}, "VERSION": {"1.3.0"}, "REQUEST": {"GetMap"}, "LAYERS": {layer}, "STYLES": {style}, "CRS": {crs}, "BBOX": {bbox},
		"WIDTH": {fmt.Sprint(w)}, "HEIGHT": {fmt.Sprint(h)}, "FORMAT": {"image/png"}, "TRANSPARENT": {"TRUE"}, "TIME": {f.Time.UTC().Format(time.RFC3339)}}
	if !f.Run.IsZero() {
		q.Set("DIM_REFERENCE_TIME", f.Run.UTC().Format(time.RFC3339))
	}
	b, kind, err := c.get(ctx, q, most)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(kind, "image/png") {
		return nil, ErrNoFrame // it answers with a text
	}
	return b, nil
}

func (p Picture) layer(f Frame) (layer, style string, err error) {
	x, ok := pictures[p]
	layer = x.seen
	if !f.Run.IsZero() {
		layer = x.ahead
	}
	if !ok || layer == "" {
		return "", "", ErrNoFrame
	}
	return layer, x.style, nil
}

// TileSize is the width and height of a radar tile. With tiles twice the
// usual size a map asks for a quarter as many.
const TileSize = 512

// MaxTileZoom is the finest zoom that has tiles of its own, in the numbering
// of tiles of 256; a pixel is then some 400 m wide, finer than the radar.
const MaxTileZoom = 8

// RadarTile returns one square of a radar picture as a PNG, for a web map. The
// numbers are those of tiles of 512, which are one zoom less than those of 256.
// It is drawn smoothly.
func (c *Client) RadarTile(ctx context.Context, p Picture, f Frame, z, x, y int) ([]byte, error) {
	layer, _, err := p.layer(f)
	if err != nil {
		return nil, err
	}
	const edge = 20037508.342789244
	side := 2 * edge / float64(int(1)<<z)
	west, north := -edge+float64(x)*side, edge-float64(y)*side
	more := marginFor(z)
	around := side * float64(more) / TileSize
	b, err := c.radarMap(ctx, layer, pictures[p].fine, "EPSG:3857", fmt.Sprintf("%.3f,%.3f,%.3f,%.3f", west-around, north-side-around, west+side+around, north+around),
		TileSize+2*more, TileSize+2*more, f, 8<<20)
	if err != nil {
		return nil, err
	}
	return smoothTile(p, b, z)
}

// Cells of an area, about 1.1 km high and as wide in the south of Canada.
const (
	CellLat = 0.01
	CellLon = 0.014
	maxCell = 1500 // in a row or column
)

// Area is a part of the map, in cells.
type Area struct {
	West, North float64
	W, H        int
}

// AreaAround covers a box with some more around it, in degrees of latitude.
func AreaAround(south, west, north, east, more float64) Area {
	west, east = west-more*CellLon/CellLat, east+more*CellLon/CellLat
	a := Area{West: math.Floor(west/CellLon) * CellLon, North: math.Ceil((north+more)/CellLat) * CellLat}
	a.W, a.H = int(math.Ceil((east-a.West)/CellLon)), int(math.Ceil((a.North-south+more)/CellLat))
	return a
}

// Center returns where the middle of a cell is.
func (a Area) Center(x, y int) Point {
	return Point{Lat: a.North - (float64(y)+0.5)*CellLat, Lon: a.West + (float64(x)+0.5)*CellLon}
}

// Cell returns the cell that a point is in, which may lie outside.
func (a Area) Cell(p Point) (x, y int) {
	return int(math.Floor((p.Lon - a.West) / CellLon)), int(math.Floor((a.North - p.Lat) / CellLat))
}

// Has reports whether a cell is inside.
func (a Area) Has(x, y int) bool { return x >= 0 && y >= 0 && x < a.W && y < a.H }

func (a Area) bbox() string {
	return fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", a.North-float64(a.H)*CellLat, a.West, a.North, a.West+float64(a.W)*CellLon)
}

// Field is a radar picture of an area in numbers: 0 for nothing, else the
// number of the step in its scale, from 1.
type Field struct {
	Area
	Steps []uint8
}

// At returns the step of a cell.
func (f *Field) At(x, y int) int { return int(f.Steps[y*f.W+x]) }

// RadarField reads a picture of an area.
func (c *Client) RadarField(ctx context.Context, p Picture, f Frame, a Area) (*Field, error) {
	layer, style, err := p.layer(f)
	if err != nil {
		return nil, err
	}
	im, err := c.areaMap(ctx, layer, style, f, a)
	if err != nil {
		return nil, err
	}
	out := &Field{Area: a, Steps: make([]uint8, a.W*a.H)}
	known := map[color.NRGBA]uint8{}
	for y := range a.H {
		for x := range a.W {
			q := color.NRGBAModel.Convert(im.At(im.Bounds().Min.X+x, im.Bounds().Min.Y+y)).(color.NRGBA)
			if q.A < 128 {
				continue
			}
			s, ok := known[q]
			if !ok {
				if s = stepOf(Scales[p], q); s == 0 {
					return nil, errColours
				}
				known[q] = s
			}
			out.Steps[y*a.W+x] = s
		}
	}
	return out, nil
}

// stepOf finds a colour, which may be a shade off.
func stepOf(scale []Step, q color.NRGBA) uint8 {
	off := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
	i := slices.IndexFunc(scale, func(s Step) bool {
		return off(s.Color.R, q.R) <= 4 && off(s.Color.G, q.G) <= 4 && off(s.Color.B, q.B) <= 4
	})
	return uint8(i + 1)
}

// RadarBlind reads where no radar sees at a time.
func (c *Client) RadarBlind(ctx context.Context, at time.Time, a Area) (*Field, error) {
	im, err := c.areaMap(ctx, blind, blindStyle, Frame{Time: at}, a)
	if err != nil {
		return nil, err
	}
	out := &Field{Area: a, Steps: make([]uint8, a.W*a.H)}
	for y := range a.H {
		for x := range a.W {
			if _, _, _, alpha := im.At(im.Bounds().Min.X+x, im.Bounds().Min.Y+y).RGBA(); alpha > 0 {
				out.Steps[y*a.W+x] = 1
			}
		}
	}
	return out, nil
}

func (c *Client) areaMap(ctx context.Context, layer, style string, f Frame, a Area) (image.Image, error) {
	if a.W < 1 || a.H < 1 || a.W > maxCell || a.H > maxCell {
		return nil, errors.New("this is too large an area for the radar")
	}
	b, err := c.radarMap(ctx, layer, style, "EPSG:4326", a.bbox(), a.W, a.H, f, 8<<20)
	if err != nil {
		return nil, err
	}
	// Its size first, so that a wrong answer cannot fill the memory.
	if g, err := png.DecodeConfig(bytes.NewReader(b)); err != nil || g.Width != a.W || g.Height != a.H {
		return nil, errors.New("the radar service sends a picture that cannot be read")
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("the radar service sends a picture that cannot be read")
	}
	return im, nil
}
