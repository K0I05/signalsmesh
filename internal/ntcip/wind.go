package ntcip

import "errors"

// Wind is what a weather station's main wind sensor measures, as the station
// gives it: speeds in tenths of m/s and directions in degrees. A nil is an
// object that the station does not have, and NoWind and NoHeading are its
// codes for an error or a missing value.
type Wind struct {
	Gust, GustDirection    *int64 // the maximum of the last 10 minutes
	Average, AvgDirection  *int64 // of the last 2 minutes
	Current, CurrDirection *int64
}

// What a station answers when it has no value.
const (
	NoWind    = missingCount
	NoHeading = 361
)

// ReadWind reads only the wind, in one or two requests, and keeps the error
// codes that ReadWeather leaves out. Versions 1 to 4 of NTCIP 1204 are read,
// each of which may have an object that another lacks.
func (c *Client) ReadWind() (Wind, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row := func(column int) string { return rowOf(essWind, column, 1) }
	var w Wind
	objects := []struct {
		to   **int64
		oids [2]string // the sensor table's, and that of version 1
	}{
		{&w.Gust, [2]string{row(8), oldWind + ".41.0"}},
		{&w.GustDirection, [2]string{row(9), oldWind + ".43.0"}},
		{&w.Average, [2]string{row(4), oldWind + ".2.0"}},
		{&w.AvgDirection, [2]string{row(5), oldWind + ".1.0"}},
		{&w.Current, [2]string{row(6), ess + ".2.4.2.0"}},
		{&w.CurrDirection, [2]string{row(7), ess + ".2.4.1.0"}},
	}
	var ask []string
	for _, o := range objects {
		ask = append(ask, o.oids[:]...)
	}
	v, err := c.get(ask...)
	if err != nil {
		return w, err
	}
	for _, o := range objects {
		for _, oid := range o.oids {
			if n, ok := v.num(oid); ok {
				*o.to = &n
				break
			}
		}
	}
	if w.Gust == nil {
		// A station that is starting may not have it yet. Ask again next time,
		// not in an hour.
		for _, oid := range ask {
			delete(c.missing, oid)
		}
		if len(v) == 0 {
			return w, errors.New("the device answers but has no wind readings (NTCIP 1204)")
		}
	}
	return w, nil
}
