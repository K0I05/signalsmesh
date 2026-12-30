package waste

import "math"

// Place is a latitude and a longitude.
type Place [2]float64

// Metres is the distance in a straight line.
func Metres(a, b Place) float64 {
	const rad = math.Pi / 180
	x := math.Pow(math.Sin((b[0]-a[0])*rad/2), 2) + math.Cos(a[0]*rad)*math.Cos(b[0]*rad)*math.Pow(math.Sin((b[1]-a[1])*rad/2), 2)
	return 2 * 6_371_000 * math.Asin(math.Sqrt(min(1, x)))
}

// steps bounds the work to make a round shorter: well below a second.
const steps = 20_000_000

// Round puts places in an order that makes a short way, and returns how long
// that is with the way back. Distances are straight lines. Without a start it
// begins at the first place.
func Round(start *Place, all []Place) ([]int, float64) {
	if len(all) == 0 {
		return nil, 0
	}
	// On a flat map, which is close enough for one round and much faster.
	const m = 6_371_000 * math.Pi / 180
	shrink := math.Cos(all[0][0] * math.Pi / 180)
	flat := func(p Place) Place { return Place{(p[0] - all[0][0]) * m, (p[1] - all[0][1]) * m * shrink} }
	way := func(a, b Place) float64 { x, y := a[0]-b[0], a[1]-b[1]; return math.Sqrt(x*x + y*y) }
	points := make([]Place, len(all))
	for i, p := range all {
		points[i] = flat(p)
	}
	// Go to the closest one each time.
	left := make([]int, len(all))
	for i := range left {
		left[i] = i
	}
	order := make([]int, 0, len(all))
	at := points[0]
	if start != nil {
		at = flat(*start)
	}
	for len(left) > 0 {
		best, by := 0, math.Inf(1)
		for i, j := range left {
			if d := way(at, points[j]); d < by {
				best, by = i, d
			}
		}
		order = append(order, left[best])
		at = points[left[best]]
		left = append(left[:best], left[best+1:]...)
	}
	// Then turn parts around as long as that makes it shorter. The round is
	// closed, with the start as its first stop if there is one.
	stops := make([]Place, 0, len(all)+1)
	ids := make([]int, 0, len(all)+1)
	if start != nil {
		stops, ids = append(stops, flat(*start)), append(ids, -1)
	}
	for _, i := range order {
		stops, ids = append(stops, points[i]), append(ids, i)
	}
	n := len(stops)
	for better, done := true, 0; better && done < steps; {
		better = false
		for i := 0; i < n-1; i++ {
			for j := i + 2; j < n; j++ {
				if done++; i == 0 && j == n-1 {
					continue
				}
				a, b, c, d := stops[i], stops[i+1], stops[j], stops[(j+1)%n]
				if way(a, c)+way(b, d) < way(a, b)+way(c, d)-0.01 {
					for l, r := i+1, j; l < r; l, r = l+1, r-1 {
						stops[l], stops[r] = stops[r], stops[l]
						ids[l], ids[r] = ids[r], ids[l]
					}
					better = true
				}
			}
		}
	}
	length := 0.0
	for i := range stops {
		length += way(stops[i], stops[(i+1)%n])
	}
	if start != nil {
		ids = ids[1:]
	}
	return ids, length
}
