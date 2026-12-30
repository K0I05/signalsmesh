package farm

// HeatStress returns the temperature humidity index (THI) that heat stress of
// cattle and pigs is judged by, from the air in °C and the relative humidity
// in %. It is the one of the US weather service of 1976, which counts in °F.
func HeatStress(air, humidity float64) (float64, bool) {
	if humidity < 0 || humidity > 100 || air < -60 || air > 70 {
		return 0, false
	}
	f := air*1.8 + 32
	return f - 0.55*(1-humidity/100)*(f-58), true
}
