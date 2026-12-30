package farm

import "testing"

// The worked examples of FAO Irrigation and Drainage Paper 56.
func TestReference(t *testing.T) {
	near(t, "example 8: sunlight above the air", above(-20, 246), 32.2, 0.05)
	near(t, "example 18: Uccle, 6 July", must(Reference(Air{Low: p(12.3), High: p(21.5), Dew: dewOf(1.409), Wind: p(2.078), Sun: p(22.07)}, 50.8, 100, 187)), 3.88, 0.03)
	near(t, "example 20: Lyon in July without sun, damp and wind", must(Reference(Air{Low: p(14.8), High: p(26.6)}, 45.72, 200, 196)), 4.56, 0.08)
	near(t, "example 14: wind at 10 m", AtTwo(3.2, 10), 2.4, 0.01)
	// Net radiation of examples 10 to 12, Rio de Janeiro in May.
	near(t, "example 11: outgoing", outgoing(19.1, 25.1, 2.1, 14.5, 18.8), 3.5, 0.05)

	if _, ok := Reference(Air{Low: p(3)}, 45, 0, 100); ok {
		t.Error("one temperature is enough?")
	}
	for _, lat := range []float64{-80, 0, 80} {
		for _, day := range []int{1, 172, 355, 366} {
			if v, ok := Reference(Air{Low: p(-30), High: p(-20)}, lat, 0, day); !ok || v < 0 || v > 3 {
				t.Errorf("%g, day %d: %g", lat, day, v)
			}
		}
	}
}

func must(v float64, ok bool) float64 {
	if !ok {
		return -999
	}
	return v
}

// dewOf is the dew point of air with a vapour pressure in kPa.
func dewOf(e float64) *float64 {
	low, high := -40.0, 40.0
	for range 50 {
		if m := (low + high) / 2; overWater(m) < e {
			low = m
		} else {
			high = m
		}
	}
	return &low
}
