// Package terrain tells how high places are, and how much of the sky the
// land around leaves open.
package terrain

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"net/http"
	"sync"
	"time"
)

const (
	// DefaultURL has the height of the whole earth as pictures ("terrarium"
	// tiles of the Terrain Tiles on AWS, free for all).
	DefaultURL = "https://elevation-tiles-prod.s3.amazonaws.com/terrarium"
	Credit     = "Terrain Tiles: heights from Mapzen, USGS, Natural Resources Canada and others"
	CreditURL  = "https://github.com/tilezen/joerd/blob/master/docs/attribution.md"

	zoom    = 12 // about 27 m for each pixel at 45° north
	size    = 256
	most    = 1 << 20
	kept    = 24 // tiles in memory, for the places after each other on a road
	reach   = 2000.0
	compass = 16
)

// Client asks for heights.
type Client struct {
	HTTP *http.Client
	URL  string

	mu    sync.Mutex
	tiles map[[2]int]image.Image
	order [][2]int
}

// New returns a client for DefaultURL.
func New() *Client { return &Client{HTTP: &http.Client{Timeout: 20 * time.Second}, URL: DefaultURL} }

// Land is what the land is like at a place.
type Land struct {
	Height float64 `json:"height"` // m above the sea
	Sky    float64 `json:"sky"`    // share of the sky that hills leave open
}

// At returns the land at a place. It knows of hills and cuts of 50 m and
// more, not of trees and buildings.
func (c *Client) At(ctx context.Context, lat, lon float64) (Land, error) {
	if math.Abs(lat) > 85 {
		return Land{}, errors.New("no heights near the poles")
	}
	h, err := c.height(ctx, lat, lon)
	if err != nil {
		return Land{}, err
	}
	out := Land{Height: math.Round(h)}
	sum := 0.0
	for i := range compass {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / compass)
		top := 0.0
		for d := 60.0; d <= reach; d *= 1.35 {
			x, err := c.height(ctx, lat+d*cos/111200, lon+d*sin/(111200*math.Cos(lat*math.Pi/180)))
			if err != nil {
				return Land{}, err
			}
			top = max(top, (x-h)/d)
		}
		sum += 1 / (1 + top*top) // the cosine of the horizon, squared
	}
	out.Sky = math.Round(100*sum/compass) / 100
	return out, nil
}

// height between the four pixels around.
func (c *Client) height(ctx context.Context, lat, lon float64) (float64, error) {
	world := float64(size) * math.Exp2(zoom)
	r := lat * math.Pi / 180
	x := (lon+180)/360*world - 0.5
	y := (1-math.Asinh(math.Tan(r))/math.Pi)/2*world - 0.5
	fx, fy := math.Floor(x), math.Floor(y)
	out := 0.0
	for i := range 2 {
		for j := range 2 {
			v, err := c.pixel(ctx, int(fx)+i, int(fy)+j)
			if err != nil {
				return 0, err
			}
			out += v * math.Abs(float64(1-i)-(x-fx)) * math.Abs(float64(1-j)-(y-fy))
		}
	}
	return out, nil
}

func (c *Client) pixel(ctx context.Context, x, y int) (float64, error) {
	n := size << zoom
	x = ((x % n) + n) % n
	y = min(max(y, 0), n-1)
	img, err := c.tile(ctx, [2]int{x / size, y / size})
	if err != nil {
		return 0, err
	}
	b := img.Bounds().Min
	r, g, bl, _ := img.At(b.X+x%size, b.Y+y%size).RGBA()
	return float64(r>>8)*256 + float64(g>>8) + float64(bl>>8)/256 - 32768, nil
}

func (c *Client) tile(ctx context.Context, k [2]int) (image.Image, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if img, ok := c.tiles[k]; ok {
		return img, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/%d/%d/%d.png", c.URL, zoom, k[0], k[1]), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, errors.New("the heights of the land cannot be reached")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the service for the heights of the land answers with status %d", res.StatusCode)
	}
	img, err := png.Decode(io.LimitReader(res.Body, most))
	if err != nil || img.Bounds().Dx() != size || img.Bounds().Dy() != size {
		return nil, errors.New("the heights of the land cannot be read")
	}
	if c.tiles == nil {
		c.tiles = map[[2]int]image.Image{}
	}
	if len(c.order) >= kept {
		delete(c.tiles, c.order[0])
		c.order = c.order[1:]
	}
	c.tiles[k], c.order = img, append(c.order, k)
	return img, nil
}
