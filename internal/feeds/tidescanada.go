package feeds

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"time"
)

const chs = "https://api-iwls.dfo-mpo.gc.ca/api/v1/stations"

// Tide gauges of Canada, also those on its Great Lakes and the St. Lawrence.
// Their licence binds whoever uses the data, so it is said before anything is
// added.
var tidesCanada = Source{
	ID: "tides-canada", Name: "Canada: tide gauges",
	About: "Water level at about 120 gauges of the Canadian Hydrographic Service on the coasts, the St. Lawrence and the Great Lakes, with the predicted tide. " +
		"By using it you accept its licence: not for navigation, not for commercial use, and not to be passed on to others.",
	Every:  600,
	Credit: "This product is not to be used for navigation. Contains data of the Canadian Hydrographic Service, which does not endorse it", CreditURL: "https://tides.gc.ca/en/licence-agreement",
	Requests: func(n int) int { return 1 + n }, Batch: 200,
	find: func(ctx context.Context, c *Client, _ Box) ([]Station, error) {
		return c.kept(ctx, "tides-canada", func(ctx context.Context) ([]Station, error) {
			var in []struct {
				ID        string  `json:"id"`
				Code      string  `json:"code"`
				Name      string  `json:"officialName"`
				Operating bool    `json:"operating"`
				Lat       float64 `json:"latitude"`
				Lon       float64 `json:"longitude"`
				Series    []struct {
					Code string `json:"code"`
				} `json:"timeSeries"`
			}
			_, err := c.getJSON(ctx, chs, 16<<20, &in)
			var out []Station
			for _, x := range in {
				measures := false
				for _, s := range x.Series {
					measures = measures || s.Code == "wlo"
				}
				if x.Operating && measures {
					out = append(out, Station{ID: x.ID, Name: x.Name + " (" + x.Code + ")", Lat: x.Lat, Lon: x.Lon, Kind: Tide})
				}
			}
			return out, err
		})
	},
	read: func(ctx context.Context, c *Client, ids []string) (map[string]Reading, error) {
		var in []struct {
			ID     string  `json:"stationId"`
			Levels []level `json:"measurementDTOs"`
		}
		if _, err := c.getJSON(ctx, chs+"/data/latest", 16<<20, &in); err != nil {
			return nil, err
		}
		newest := map[string]level{}
		for _, x := range in {
			newest[x.ID] = lastLevel(x.Levels)
		}
		// First those without a level, before tide tables use up the requests.
		ids = slices.Clone(ids)
		slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(newest[a].At.Unix(), newest[b].At.Unix()) })
		out := map[string]Reading{}
		for _, id := range ids {
			l := newest[id]
			if l.Value == nil {
				// That list goes back 20 minutes, and some gauges send less often.
				now := c.now()
				table, err := c.levels(ctx, id, "wlo", "ONE_MINUTE", now.Add(-3*time.Hour), now)
				if l = lastLevel(table); l.Value == nil {
					out[id] = Reading{Err: err}
					continue
				}
			}
			v := map[string]any{}
			put(v, "water_level", l.Value, 1)
			put(v, "water_level_predicted", c.canadianTide(ctx, id, l.At), 1)
			out[id] = Reading{Samples: []Sample{{At: l.At, Values: v}}}
		}
		return out, ctx.Err()
	},
}

type level struct {
	At    time.Time `json:"eventDate"`
	Value *float64  `json:"value"`
	Check string    `json:"qcFlagCode"`
}

// lastLevel returns the newest that is not questionable, which is check 3.
func lastLevel(table []level) (newest level) {
	for _, l := range table {
		if l.Value != nil && l.Check != "3" && l.At.After(newest.At) {
			newest = l
		}
	}
	return newest
}

// tideAsks is how many single gauges are asked for in a minute. The service
// allows 30 requests in all, and 3 in a second.
const tideAsks = 20

var errLater = errors.New("too many gauges at once, this one has to wait for the next look")

// levels asks for one series of one gauge.
func (c *Client) levels(ctx context.Context, station, series, resolution string, from, to time.Time) (table []level, err error) {
	if !c.mayAsk() {
		return nil, errLater
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(tidePause):
	}
	q := url.Values{"time-series-code": {series}, "resolution": {resolution}, "from": {from.UTC().Format(time.RFC3339)}, "to": {to.UTC().Format(time.RFC3339)}}
	_, err = c.getJSON(ctx, chs+"/"+url.PathEscape(station)+"/data?"+q.Encode(), 4<<20, &table)
	return table, err
}

// canadianTide returns the predicted water level at a time, or nil when the
// gauge has no tides, or its table has to wait for the next look.
func (c *Client) canadianTide(ctx context.Context, station string, at time.Time) *float64 {
	c.mu.Lock()
	table := c.tables[station]
	c.mu.Unlock()
	if v := between(table, at); v != nil {
		return v
	}
	key := station + " predictions"
	if c.isQuiet(key) {
		return nil
	}
	from := at.UTC().Truncate(time.Hour)
	table, err := c.levels(ctx, station, "wlp", "FIFTEEN_MINUTES", from, from.Add(48*time.Hour))
	if err != nil {
		return nil
	}
	if len(table) == 0 {
		c.beQuiet(key)
		return nil
	}
	c.mu.Lock()
	if c.tables == nil {
		c.tables = map[string][]level{}
	}
	c.tables[station] = table
	c.mu.Unlock()
	return between(table, at)
}

var tidePause = 400 * time.Millisecond // a variable for the tests

// mayAsk counts the single gauges of the last minute.
func (c *Client) mayAsk() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.asked = slices.DeleteFunc(c.asked, func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if len(c.asked) >= tideAsks {
		return false
	}
	c.asked = append(c.asked, now)
	return true
}

// between reads a table at a time that may lie between two of its lines.
func between(table []level, at time.Time) *float64 {
	for i := 1; i < len(table); i++ {
		a, b := table[i-1], table[i]
		if at.Before(a.At) || at.After(b.At) || a.Value == nil || b.Value == nil || !b.At.After(a.At) || b.At.Sub(a.At) > time.Hour {
			continue
		}
		v := *a.Value + (*b.Value-*a.Value)*float64(at.Sub(a.At))/float64(b.At.Sub(a.At))
		return &v
	}
	return nil
}
