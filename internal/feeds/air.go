package feeds

import (
	"context"
	"time"
)

// The Air Quality Health Index of towns in Canada, as it was in the last hour.
var air = Source{
	ID: "aqhi", Name: "Canada: Air Quality Health Index",
	About:  "The index of about 120 towns and parts of cities, new every hour. It comes without the pollutants behind it.",
	Every:  900,
	Credit: "Contains information licenced under the Data Server End-use Licence of Environment and Climate Change Canada", CreditURL: "https://eccc-msc.github.io/open-data/licence/readme_en",
	Requests: func(int) int { return 1 }, Batch: 200, Canada: true,
	find: func(ctx context.Context, c *Client, _ Box) ([]Station, error) {
		return c.kept(ctx, "aqhi", func(ctx context.Context) ([]Station, error) {
			got, err := c.aqhi(ctx)
			var out []Station
			for _, f := range got {
				if at := f.Geometry.Coordinates; len(at) >= 2 {
					out = append(out, Station{ID: f.Properties.ID, Name: f.Properties.Name, Lon: at[0], Lat: at[1], Kind: Air})
				}
			}
			return out, err
		})
	},
	read: func(ctx context.Context, c *Client, _ []string) (map[string]Reading, error) {
		got, err := c.aqhi(ctx)
		if err != nil {
			return nil, err
		}
		out := map[string]Reading{}
		for _, f := range got {
			p := f.Properties
			// The newest of a town that stopped reporting can be days old.
			if c.now().Sub(p.At) > 6*time.Hour {
				continue
			}
			v := map[string]any{}
			put(v, "aqhi", p.AQHI, 1)
			out[p.ID] = Reading{Samples: []Sample{{At: p.At, Values: v}}}
		}
		return out, nil
	},
}

type town struct {
	Geometry struct {
		Coordinates []float64 `json:"coordinates"`
	} `json:"geometry"`
	Properties struct {
		ID   string    `json:"location_id"`
		Name string    `json:"location_name_en"`
		At   time.Time `json:"observation_datetime"`
		AQHI *float64  `json:"aqhi"`
	} `json:"properties"`
}

func (c *Client) aqhi(ctx context.Context) ([]town, error) {
	var in struct {
		Features []town `json:"features"`
	}
	_, err := c.getJSON(ctx, canadaAPI+"aqhi-observations-realtime/items?f=json&latest=true&limit=1000", 8<<20, &in)
	return in.Features, err
}
