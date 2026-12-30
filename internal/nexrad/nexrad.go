// Package nexrad reads pictures of the weather radars of the United States,
// put together every 5 minutes by the Iowa Environmental Mesonet of Iowa State
// University. They show the strength of the echo in dBZ, 0.5 km fine, and have
// no part for the time ahead.
package nexrad

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultURL is the service.
	DefaultURL = "https://mesonet.agron.iastate.edu"
	// Credit names the source.
	Credit = "NEXRAD radar mosaic: Iowa Environmental Mesonet, Iowa State University, from data of the US National Weather Service"
	// CreditURL has its terms.
	CreditURL = "https://mesonet.agron.iastate.edu/disclaimer.php"
	// Every is the time between two pictures.
	Every = 5 * time.Minute
	// MaxTileZoom is the finest zoom with tiles of its own, in the numbering of
	// tiles of 256.
	MaxTileZoom = 9
	// Least is the weakest echo that is shown, in dBZ. Below are insects, dust
	// and noise.
	Least = 5

	tileSize = 512
	agent    = "road-weather-client/1.0"
)

const (
	tries      = 5 // for connections that fail
	triesBusy  = 2 // for answers that say that the service has trouble
	headerWait = 15 * time.Second
)

// connectWait is how long a try to connect may take. The service lets many of
// them run out, while the next one is answered at once.
var connectWait = 3 * time.Second

// New returns a client that keeps its connections, so that it needs few.
func New(address string) *Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: connectWait, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = connectWait
	t.ResponseHeaderTimeout = headerWait
	t.MaxIdleConnsPerHost = 6
	t.IdleConnTimeout = 5 * time.Minute
	return &Client{HTTP: &http.Client{Timeout: 30 * time.Second, Transport: t}, URL: address}
}

// Client asks the service.
type Client struct {
	HTTP *http.Client
	URL  string // DefaultURL if empty
}

// Step is a colour of the pictures and the dBZ from which on it is used.
type Step struct {
	From  float64
	Color color.NRGBA
}

// palette are the colours of the pictures from -32 dBZ on, 0.5 dBZ each.
var palette = func() []color.NRGBA {
	raw, err := hex.DecodeString(colours)
	if err != nil {
		panic(err)
	}
	out := make([]color.NRGBA, len(raw)/3)
	for i := range out {
		out[i] = color.NRGBA{raw[3*i], raw[3*i+1], raw[3*i+2], 255}
	}
	return out
}()

// Scale is a legend of them.
var Scale = func() []Step {
	var out []Step
	for dbz := float64(Least); dbz <= 75; dbz += 5 {
		out = append(out, Step{dbz, palette[int((dbz+32)*2)]})
	}
	return out
}()

var hidden = func() map[color.NRGBA]bool {
	out := map[color.NRGBA]bool{}
	for i, c := range palette[:(Least+32)*2] {
		_ = i
		out[c] = true
	}
	return out
}()

// get asks again when the service cannot be reached or has trouble.
func (c *Client) get(ctx context.Context, address string, most int64) ([]byte, string, error) {
	for n := 1; ; n++ {
		b, kind, again, err := c.once(ctx, address, most)
		if err == nil || n >= again {
			return b, kind, err
		}
		select {
		case <-ctx.Done():
			return nil, "", err
		case <-time.After(time.Duration(n) * 200 * time.Millisecond):
		}
	}
}

// once asks once, and says how many tries are worth it if that fails.
func (c *Client) once(ctx context.Context, address string, most int64) (_ []byte, kind string, again int, _ error) {
	base := c.URL
	if base == "" {
		base = DefaultURL
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, base+address, nil)
	if err != nil {
		return nil, "", 0, err
	}
	r.Header.Set("User-Agent", agent)
	resp, err := c.HTTP.Do(r)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		var late net.Error
		if errors.As(err, &late) && late.Timeout() {
			return nil, "", tries, errors.New("the US radar service does not answer in time")
		}
		return nil, "", tries, fmt.Errorf("the US radar service cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode >= 500 {
			again = triesBusy
		}
		return nil, "", again, fmt.Errorf("the US radar service answers with status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil || int64(len(b)) > most {
		return nil, "", triesBusy, errors.New("the US radar service broke off")
	}
	return b, resp.Header.Get("Content-Type"), 0, nil
}

// Newest returns the time of the newest picture.
func (c *Client) Newest(ctx context.Context) (time.Time, error) {
	b, _, err := c.get(ctx, "/data/gis/images/4326/USCOMP/n0q_0.json", 1<<20)
	if err != nil {
		return time.Time{}, err
	}
	var in struct {
		Meta struct {
			Valid time.Time `json:"valid"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(b, &in); err != nil || in.Meta.Valid.IsZero() {
		return time.Time{}, errors.New("the US radar service does not say which pictures it has")
	}
	return in.Meta.Valid.UTC().Truncate(Every), nil
}

// Tile returns one square of a picture as a PNG, with the numbers of tiles of
// 512, which are one zoom less than those of 256.
func (c *Client) Tile(ctx context.Context, at time.Time, z, x, y int) ([]byte, error) {
	const edge = 20037508.342789244
	side := 2 * edge / float64(int(1)<<z)
	west, north := -edge+float64(x)*side, edge-float64(y)*side
	q := url.Values{"SERVICE": {"WMS"}, "VERSION": {"1.1.1"}, "REQUEST": {"GetMap"}, "LAYERS": {"nexrad-n0q-wmst"}, "STYLES": {""}, "SRS": {"EPSG:3857"},
		"BBOX": {fmt.Sprintf("%.3f,%.3f,%.3f,%.3f", west, north-side, west+side, north)}, "WIDTH": {fmt.Sprint(tileSize)}, "HEIGHT": {fmt.Sprint(tileSize)},
		"FORMAT": {"image/png"}, "TRANSPARENT": {"true"}, "TIME": {at.UTC().Format(time.RFC3339)}}
	b, kind, err := c.get(ctx, "/cgi-bin/wms/nexrad/n0q-t.cgi?"+q.Encode(), 8<<20)
	if err != nil {
		return nil, err
	}
	broken := errors.New("the US radar service sends a picture that cannot be read")
	if !strings.HasPrefix(kind, "image/png") {
		return nil, broken
	}
	if g, err := png.DecodeConfig(bytes.NewReader(b)); err != nil || g.Width != tileSize || g.Height != tileSize {
		return nil, broken
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, broken
	}
	out := image.NewNRGBA(image.Rect(0, 0, tileSize, tileSize))
	min := im.Bounds().Min
	for y := range tileSize {
		for x := range tileSize {
			if q := color.NRGBAModel.Convert(im.At(min.X+x, min.Y+y)).(color.NRGBA); q.A == 255 && !hidden[q] {
				out.SetNRGBA(x, y, q)
			}
		}
	}
	var buf bytes.Buffer
	err = png.Encode(&buf, out)
	return buf.Bytes(), err
}
