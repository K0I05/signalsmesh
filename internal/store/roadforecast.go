package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

const (
	roadForecastDays = 14
	roadScoreDays    = 400
	roadWeatherDays  = 3
	// roadBin is how finely the past is read for a forecast.
	roadBin = 10 * time.Minute
)

// RoadStation is a weather station whose road is forecast.
type RoadStation struct {
	ID             string
	Setup          json.RawMessage
	Cell           string // of the public weather
	CellAt         time.Time
	Hour           time.Time // of its last forecast or try
	Run            time.Time // of the public weather that it knew
	Problem        string
	WeatherProblem string
	Soon           bool
	Memory         *roadcast.Memory
	Source         string // the forecast in use
}

const roadStationCols = `a.resource_id::text, a.value, coalesce(r.cell, ''), coalesce(r.cell_at, 'epoch'), coalesce(r.hour, 'epoch'), coalesce(r.run, 'epoch'),
	coalesce(r.problem, ''), coalesce(r.weather_problem, ''), coalesce(r.soon, false), r.memory, coalesce(r.source, '')
	FROM device_attributes a LEFT JOIN road_stations r ON r.resource_id = a.resource_id
	WHERE a.scope = 'server' AND a.key = '` + roadcast.SetupKey + `'`

func scanRoadStation(r pgx.CollectableRow) (RoadStation, error) {
	var x RoadStation
	return x, r.Scan(&x.ID, &x.Setup, &x.Cell, &x.CellAt, &x.Hour, &x.Run, &x.Problem, &x.WeatherProblem, &x.Soon, &x.Memory, &x.Source)
}

// roadEnabled is true for setups that are switched on.
const roadEnabled = ` AND a.value @> '{"enabled": true}'`

// RoadStations returns the stations whose road is forecast.
func (s *Store) RoadStations(ctx context.Context) ([]RoadStation, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roadStationCols+roadEnabled+` ORDER BY a.resource_id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRoadStation)
}

// RoadStation returns one station. A station without a setup is not found.
func (s *Store) RoadStation(ctx context.Context, id string) (RoadStation, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roadStationCols+` AND a.resource_id = $1::uuid`, uid(id))
	if err != nil {
		return RoadStation{}, mapErr(err)
	}
	x, err := pgx.CollectExactlyOneRow(rows, scanRoadStation)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return x, err
}

// DueRoadStations returns stations that have no forecast of this hour yet, or
// one from before its setup changed or newer public weather came. Of
// parts, it looks at the stations of one, so that servers can share them.
func (s *Store) DueRoadStations(ctx context.Context, hour time.Time, part, parts, limit int) ([]RoadStation, error) {
	rows, err := s.db.Query(ctx, `SELECT `+roadStationCols+roadEnabled+`
		AND get_byte(uuid_send(a.resource_id), 15) % $3 = $2
		AND (r.hour IS NULL OR r.hour < $1 OR r.again OR r.problem = '' AND NOT a.value @> '{"weather": "station"}' AND EXISTS (
			SELECT 1 FROM road_weather w WHERE w.cell = r.cell AND w.weather IS NOT NULL AND (r.run IS NULL OR w.run > r.run)))
		ORDER BY coalesce(r.hour, 'epoch'), a.resource_id LIMIT $4`, hour, part, parts, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRoadStation)
}

// SetRoadCell keeps which point of the public weather is a station's. A try
// that did not know the place is made again.
func (s *Store) SetRoadCell(ctx context.Context, id, cell string, now time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO road_stations (resource_id, cell, cell_at) VALUES ($1::uuid, $2, $3)
		ON CONFLICT (resource_id) DO UPDATE SET cell = EXCLUDED.cell, cell_at = EXCLUDED.cell_at, again = true`, uid(id), cell, now)
	return mapErr(err)
}

// RoadWeatherState is how asking for the public weather goes.
type RoadWeatherState struct {
	Run       time.Time
	CheckedAt time.Time
	Problem   string
}

// RoadWeatherState returns it.
func (s *Store) RoadWeatherState(ctx context.Context) (RoadWeatherState, error) {
	var x RoadWeatherState
	err := s.db.QueryRow(ctx, `SELECT coalesce(run, 'epoch'), coalesce(checked_at, 'epoch'), problem FROM road_weather_state`).
		Scan(&x.Run, &x.CheckedAt, &x.Problem)
	return x, err
}

// SetRoadWeatherState keeps it.
func (s *Store) SetRoadWeatherState(ctx context.Context, x RoadWeatherState) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		_, err := tx.db.Exec(ctx, `UPDATE road_weather_state SET run = $1, checked_at = $2, problem = $3`, x.Run, x.CheckedAt, x.Problem)
		return err
	})
}

// RoadWeatherMissing returns which cells have nothing of a run.
func (s *Store) RoadWeatherMissing(ctx context.Context, cells []string, run time.Time) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT c FROM unnest($1::text[]) c WHERE NOT EXISTS (SELECT 1 FROM road_weather w WHERE w.cell = c AND w.run = $2) ORDER BY c`, cells, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetRoadWeather keeps the weather of a cell; nil if there is none for it.
func (s *Store) SetRoadWeather(ctx context.Context, cell string, run time.Time, w []roadcast.Weather) error {
	var b []byte
	if w != nil {
		var err error
		if b, err = json.Marshal(w); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(ctx, `INSERT INTO road_weather (cell, run, weather) VALUES ($1, $2, $3)
		ON CONFLICT (cell, run) DO UPDATE SET weather = EXCLUDED.weather`, cell, run, b)
	return err
}

// RoadWeather returns the newest weather of a cell, with the run it is from.
// There may be none: outside says that the public forecast does not cover it.
func (s *Store) RoadWeather(ctx context.Context, cell string) (w []roadcast.Weather, run time.Time, outside bool, err error) {
	var b []byte
	err = s.db.QueryRow(ctx, `SELECT run, weather FROM road_weather WHERE cell = $1 ORDER BY run DESC LIMIT 1`, cell).Scan(&run, &b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, time.Time{}, false, nil
	} else if err != nil {
		return nil, time.Time{}, false, err
	}
	if b == nil {
		return nil, run, true, nil
	}
	return w, run, false, json.Unmarshal(b, &w)
}

// RoadReadings returns what a station measured from from up to and including
// to, in steps of ten minutes, and when it sent the last of it.
func (s *Store) RoadReadings(ctx context.Context, id string, setup roadcast.Setup, from, to time.Time) (list []roadcast.Reading, last time.Time, err error) {
	rows, err := s.db.Query(ctx, `SELECT date_bin($5::interval, ts, 'epoch'::timestamptz) AS bin, stream, max(ts),
			avg(num) FILTER (WHERE num <> 'NaN'), (array_agg(txt ORDER BY ts DESC) FILTER (WHERE txt IS NOT NULL))[1]
		FROM stream_points WHERE resource_id = $1::uuid AND stream = ANY($2) AND ts > $3 AND ts <= $4 AND `+notBad+`
		GROUP BY 1, 2 ORDER BY 1`, uid(id), setup.Reads(), from, to, roadBin.String())
	if err != nil {
		return nil, last, mapErr(err)
	}
	var bin, at, current, newest time.Time
	var stream string
	var num *float64
	var txt *string
	nums, txts := map[string]*float64{}, map[string]string{}
	flush := func() {
		if len(nums)+len(txts) > 0 {
			r := setup.Reading(func(k string) *float64 { return nums[k] }, func(k string) string { return txts[k] })
			r.Time = newest
			list = append(list, r)
		}
		nums, txts, newest = map[string]*float64{}, map[string]string{}, time.Time{}
	}
	_, err = pgx.ForEachRow(rows, []any{&bin, &stream, &at, &num, &txt}, func() error {
		if !bin.Equal(current) {
			flush()
			current = bin
		}
		if num != nil {
			v := *num
			nums[stream] = &v
		}
		if txt != nil {
			txts[stream] = *txt
		}
		if at.After(newest) {
			newest = at
		}
		if at.After(last) {
			last = at
		}
		return nil
	})
	flush()
	return list, last, err
}

// RoadForecast is a forecast as it is kept.
type RoadForecast struct {
	Source string    `json:"source"`
	MadeAt time.Time `json:"madeAt"`
	RoadForecastBody
}

// RoadForecastBody is what it says.
type RoadForecastBody struct {
	Hours    []roadcast.Hour `json:"hours"`
	Measured bool            `json:"measured"`        // the grip starts from a sensor's
	Run      *time.Time      `json:"run,omitempty"`   // when the weather forecast was made
	Place    string          `json:"place,omitempty"` // whose it is, such as an airport
}

// RoadScore is how a forecast did when its time came.
type RoadScore struct {
	Source string
	Lead   int // hours
	Day    time.Time
	// Off is the forecast road temperature less the measured one; StayOff is
	// that of the road as it was when the forecast was made.
	Off, StayOff       float64
	Within             bool // the measured one was in the range given
	Cold, ColdForecast bool // 0 °C or less
	Ice                *bool
	IceForecast        bool
	GripOff            *float64
	AirOff             *float64
}

// RoadOutcome is all that one round found about a station.
type RoadOutcome struct {
	Hour           time.Time
	Run            time.Time // of the newest public weather, zero if there is none
	Problem        string
	WeatherProblem string
	Soon           bool
	Memory         *roadcast.Memory
	Source         string // the forecast in use
	Forecasts      []RoadForecast
	Scores         []RoadScore
}

// SetRoadOutcome keeps what a round found.
func (s *Store) SetRoadOutcome(ctx context.Context, id string, o RoadOutcome) error {
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		var run *time.Time
		if !o.Run.IsZero() {
			run = &o.Run
		}
		if _, err := tx.db.Exec(ctx, `INSERT INTO road_stations (resource_id, hour, run, problem, weather_problem, soon, memory, source) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (resource_id) DO UPDATE SET hour = EXCLUDED.hour, run = EXCLUDED.run, problem = EXCLUDED.problem,
				weather_problem = EXCLUDED.weather_problem, soon = EXCLUDED.soon, again = false, source = EXCLUDED.source, memory = coalesce(EXCLUDED.memory, road_stations.memory)`,
			uid(id), o.Hour, run, o.Problem, o.WeatherProblem, o.Soon, o.Memory, o.Source); err != nil {
			return mapErr(err)
		}
		for _, f := range o.Forecasts {
			if _, err := tx.db.Exec(ctx, `INSERT INTO road_forecasts (resource_id, source, made_at, forecast) VALUES ($1::uuid, $2, $3, $4)
				ON CONFLICT (resource_id, source, made_at) DO UPDATE SET forecast = EXCLUDED.forecast`, uid(id), f.Source, f.MadeAt, f.RoadForecastBody); err != nil {
				return mapErr(err)
			}
		}
		one := func(v bool) int {
			if v {
				return 1
			}
			return 0
		}
		for _, c := range o.Scores {
			ice, gripN, gripOff := c.Ice != nil && *c.Ice, 0, 0.0
			if c.GripOff != nil {
				gripN, gripOff = 1, max(*c.GripOff, -*c.GripOff)
			}
			airN, airOff := 0, 0.0
			if c.AirOff != nil {
				airN, airOff = 1, max(*c.AirOff, -*c.AirOff)
			}
			if _, err := tx.db.Exec(ctx, `INSERT INTO road_scores AS r (resource_id, source, lead, day, n, off, warm, stay_off, within,
					cold_hit, cold_miss, cold_false, ice_n, ice_hit, ice_miss, ice_false, grip_n, grip_off, air_n, air_off)
				VALUES ($1::uuid, $2, $3, $4, 1, abs($5::float8), $5, abs($6::float8), $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
				ON CONFLICT (resource_id, source, lead, day) DO UPDATE SET n = r.n + 1, off = r.off + EXCLUDED.off, warm = r.warm + EXCLUDED.warm,
					stay_off = r.stay_off + EXCLUDED.stay_off, within = r.within + EXCLUDED.within, cold_hit = r.cold_hit + EXCLUDED.cold_hit,
					cold_miss = r.cold_miss + EXCLUDED.cold_miss, cold_false = r.cold_false + EXCLUDED.cold_false, ice_n = r.ice_n + EXCLUDED.ice_n,
					ice_hit = r.ice_hit + EXCLUDED.ice_hit, ice_miss = r.ice_miss + EXCLUDED.ice_miss, ice_false = r.ice_false + EXCLUDED.ice_false,
					grip_n = r.grip_n + EXCLUDED.grip_n, grip_off = r.grip_off + EXCLUDED.grip_off,
					air_n = r.air_n + EXCLUDED.air_n, air_off = r.air_off + EXCLUDED.air_off`,
				uid(id), c.Source, c.Lead, c.Day, c.Off, c.StayOff, one(c.Within), one(c.Cold && c.ColdForecast), one(c.Cold && !c.ColdForecast), one(!c.Cold && c.ColdForecast),
				one(c.Ice != nil), one(ice && c.IceForecast), one(ice && !c.IceForecast), one(c.Ice != nil && !ice && c.IceForecast), gripN, gripOff, airN, airOff); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// RoadForecasts returns the forecasts of a station that were made at some
// times, or the newest of each source if there are none.
func (s *Store) RoadForecasts(ctx context.Context, id string, made []time.Time) ([]RoadForecast, error) {
	sql, args := `SELECT DISTINCT ON (source) source, made_at, forecast FROM road_forecasts WHERE resource_id = $1::uuid ORDER BY source, made_at DESC`, []any{uid(id)}
	if len(made) > 0 {
		sql, args = `SELECT source, made_at, forecast FROM road_forecasts WHERE resource_id = $1::uuid AND made_at = ANY($2) ORDER BY source, made_at`, append(args, made)
	}
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RoadForecast, error) {
		var f RoadForecast
		return f, r.Scan(&f.Source, &f.MadeAt, &f.RoadForecastBody)
	})
}

// RoadScoreSum is how forecasts of one sort did over some days.
type RoadScoreSum struct {
	Source    string   `json:"source"`
	Lead      int      `json:"lead"` // hours
	N         int      `json:"n"`
	Off       float64  `json:"off"`     // °C, how far off on average
	Warm      float64  `json:"warm"`    // °C, too warm on average, or too cold if below 0
	StayOff   float64  `json:"stayOff"` // °C, had the road stayed as it was
	Within    float64  `json:"within"`  // share in the range given
	ColdHit   int      `json:"coldHit"`
	ColdMiss  int      `json:"coldMiss"`
	ColdFalse int      `json:"coldFalse"`
	IceN      int      `json:"iceN"`
	IceHit    int      `json:"iceHit"`
	IceMiss   int      `json:"iceMiss"`
	IceFalse  int      `json:"iceFalse"`
	GripN     int      `json:"gripN"`
	GripOff   *float64 `json:"gripOff,omitempty"`
	AirOff    *float64 `json:"airOff,omitempty"` // °C
}

// RoadScores sums up how the forecasts of a station did since a day.
func (s *Store) RoadScores(ctx context.Context, id string, since time.Time) ([]RoadScoreSum, error) {
	rows, err := s.db.Query(ctx, `SELECT source, lead, sum(n)::int, sum(off) / sum(n), sum(warm) / sum(n), sum(stay_off) / sum(n), sum(within)::float8 / sum(n),
			sum(cold_hit)::int, sum(cold_miss)::int, sum(cold_false)::int, sum(ice_n)::int, sum(ice_hit)::int, sum(ice_miss)::int, sum(ice_false)::int,
			sum(grip_n)::int, sum(grip_off) / nullif(sum(grip_n), 0), sum(air_off) / nullif(sum(air_n), 0)
		FROM road_scores WHERE resource_id = $1::uuid AND day >= $2::date GROUP BY source, lead ORDER BY source, lead`, uid(id), since)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RoadScoreSum, error) {
		var x RoadScoreSum
		return x, r.Scan(&x.Source, &x.Lead, &x.N, &x.Off, &x.Warm, &x.StayOff, &x.Within, &x.ColdHit, &x.ColdMiss, &x.ColdFalse,
			&x.IceN, &x.IceHit, &x.IceMiss, &x.IceFalse, &x.GripN, &x.GripOff, &x.AirOff)
	})
}

// RoadScoreDays returns how the forecasts for some hours ahead did, by day.
func (s *Store) RoadScoreDays(ctx context.Context, id string, since time.Time, leads []int) ([]roadcast.Day, error) {
	rows, err := s.db.Query(ctx, `SELECT source, day::timestamptz, sum(n)::int, sum(off) FROM road_scores
		WHERE resource_id = $1::uuid AND day >= $2::date AND lead = ANY($3) GROUP BY source, day`, uid(id), since, leads)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[roadcast.Day])
}

// ForecastPoint is the forecast of a source for a place.
type ForecastPoint struct {
	Source, Cell string
	Due          time.Time
	Issued       *time.Time
	Place        string
	Weather      []roadcast.Weather // nil if there is none
	Problem      string
	Fails        int
}

// ForecastPoints returns those there are for some cells, without the weather.
func (s *Store) ForecastPoints(ctx context.Context, source string, cells []string) (map[string]ForecastPoint, error) {
	rows, err := s.db.Query(ctx, `SELECT source, cell, due, issued, place, problem, fails FROM forecast_points WHERE source = $1 AND cell = ANY($2)`, source, cells)
	if err != nil {
		return nil, err
	}
	out := map[string]ForecastPoint{}
	var x ForecastPoint
	_, err = pgx.ForEachRow(rows, []any{&x.Source, &x.Cell, &x.Due, &x.Issued, &x.Place, &x.Problem, &x.Fails}, func() error {
		out[x.Cell] = x
		return nil
	})
	return out, err
}

// ForecastsFor returns all forecasts for a cell, and one's own for a device.
func (s *Store) ForecastsFor(ctx context.Context, cell, device string) (map[string]ForecastPoint, error) {
	rows, err := s.db.Query(ctx, `SELECT source, cell, due, issued, place, problem, fails, weather FROM forecast_points
		WHERE cell = $1 AND source <> $3 OR cell = $2 AND source = $3`, cell, device, roadcast.Own)
	if err != nil {
		return nil, err
	}
	out := map[string]ForecastPoint{}
	for rows.Next() {
		var x ForecastPoint
		if err := rows.Scan(&x.Source, &x.Cell, &x.Due, &x.Issued, &x.Place, &x.Problem, &x.Fails, &x.Weather); err != nil {
			rows.Close()
			return nil, err
		}
		out[x.Source] = x
	}
	return out, rows.Err()
}

// SetForecastPoint keeps a forecast. Without weather, the one before stays,
// unless gone says that there is none for this place. Stations that had to do
// without the weather they should have are looked at again.
func (s *Store) SetForecastPoint(ctx context.Context, x ForecastPoint, gone bool) error {
	var b []byte
	if x.Weather != nil {
		var err error
		if b, err = json.Marshal(x.Weather); err != nil {
			return err
		}
	}
	return s.InTx(ctx, func(tx *Store) error {
		if err := holds(ctx, tx.db); err != nil {
			return err
		}
		_, err := tx.db.Exec(ctx, `INSERT INTO forecast_points AS f (source, cell, due, issued, place, weather, problem, fails) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (source, cell) DO UPDATE SET due = EXCLUDED.due, problem = EXCLUDED.problem, fails = EXCLUDED.fails,
				issued = CASE WHEN $9 OR EXCLUDED.weather IS NOT NULL THEN EXCLUDED.issued ELSE f.issued END,
				place = CASE WHEN $9 OR EXCLUDED.weather IS NOT NULL THEN EXCLUDED.place ELSE f.place END,
				weather = CASE WHEN $9 OR EXCLUDED.weather IS NOT NULL THEN EXCLUDED.weather ELSE f.weather END`,
			x.Source, x.Cell, x.Due, x.Issued, x.Place, b, x.Problem, x.Fails, gone)
		if err != nil || b == nil {
			return err
		}
		_, err = tx.db.Exec(ctx, `UPDATE road_stations SET again = true WHERE weather_problem <> '' AND (cell = $1 OR resource_id::text = $1)`, x.Cell)
		return err
	})
}

// PruneRoadForecasts deletes what is no longer needed.
func (s *Store) PruneRoadForecasts(ctx context.Context, now time.Time) error {
	for _, q := range []struct {
		sql  string
		days int
	}{
		{`DELETE FROM road_forecasts WHERE made_at < $1`, roadForecastDays},
		{`DELETE FROM road_scores WHERE day < $1`, roadScoreDays},
		{`DELETE FROM road_weather WHERE run < $1`, roadWeatherDays},
		{`DELETE FROM forecast_points WHERE due < $1`, roadWeatherDays},
	} {
		if _, err := s.db.Exec(ctx, q.sql, now.AddDate(0, 0, -q.days)); err != nil {
			return err
		}
	}
	return nil
}
