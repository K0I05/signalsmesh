package lorawan

import (
	"fmt"
	"math"
	"strings"
)

// Region holds the regional parameters the server needs: which data rate
// a gateway's "SF7BW125" means, and where to answer.
type Region struct {
	Name    string
	up      map[string]int // datr string -> uplink DR
	down    map[int]string // downlink DR -> datr string
	maxDown map[int]int    // downlink DR -> largest FRMPayload + FOpts
	rx1DR   func(upDR int) int
	rx1Freq func(upFreq float64, upDR int) float64
	RX2Freq float64
	RX2DR   int
	TxPower int // dBm
}

// RX1 returns the frequency and data rate for the first receive window.
func (r *Region) RX1(upFreq float64, upDR int) (float64, int) {
	return r.rx1Freq(upFreq, upDR), r.rx1DR(upDR)
}

// Datr turns a downlink data rate into the gateway's datr string.
func (r *Region) Datr(dr int) string { return r.down[dr] }

// UplinkDR reads a gateway's datr string.
func (r *Region) UplinkDR(datr string) (int, bool) {
	dr, ok := r.up[strings.ToUpper(datr)]
	return dr, ok
}

// MaxPayload is the most FRMPayload plus FOpts bytes a downlink can carry
// at a data rate.
func (r *Region) MaxPayload(dr int) int { return r.maxDown[dr] }

func round(f float64) float64 { return math.Round(f*1e4) / 1e4 }

// EU868 is Europe's 863-870 MHz band.
var EU868 = &Region{
	Name: "EU868",
	up: map[string]int{"SF12BW125": 0, "SF11BW125": 1, "SF10BW125": 2, "SF9BW125": 3, "SF8BW125": 4,
		"SF7BW125": 5, "SF7BW250": 6},
	down: map[int]string{0: "SF12BW125", 1: "SF11BW125", 2: "SF10BW125", 3: "SF9BW125", 4: "SF8BW125",
		5: "SF7BW125", 6: "SF7BW250"},
	maxDown: map[int]int{0: 51, 1: 51, 2: 51, 3: 115, 4: 222, 5: 222, 6: 222},
	rx1DR:   func(up int) int { return up },
	rx1Freq: func(f float64, _ int) float64 { return f },
	RX2Freq: 869.525, RX2DR: 0, TxPower: 14,
}

// US915 is the 902-928 MHz band of North America.
var US915 = &Region{
	Name: "US915",
	up:   map[string]int{"SF10BW125": 0, "SF9BW125": 1, "SF8BW125": 2, "SF7BW125": 3, "SF8BW500": 4},
	down: map[int]string{8: "SF12BW500", 9: "SF11BW500", 10: "SF10BW500", 11: "SF9BW500", 12: "SF8BW500",
		13: "SF7BW500"},
	maxDown: map[int]int{8: 53, 9: 129, 10: 242, 11: 242, 12: 242, 13: 242},
	rx1DR: func(up int) int {
		if up >= 4 {
			return 13
		}
		return 10 + up
	},
	rx1Freq: func(f float64, dr int) float64 {
		ch := int(math.Round((f - 902.3) / 0.2)) // 125 kHz channels 0-63
		if dr == 4 {
			ch = 64 + int(math.Round((f-903.0)/1.6)) // 500 kHz channels 64-71
		}
		return round(923.3 + 0.6*float64(ch%8))
	},
	RX2Freq: 923.3, RX2DR: 8, TxPower: 20,
}

// Regions by name.
var Regions = map[string]*Region{"EU868": EU868, "US915": US915}

// RegionByName finds a region, case-insensitively.
func RegionByName(name string) (*Region, error) {
	if r, ok := Regions[strings.ToUpper(name)]; ok {
		return r, nil
	}
	return nil, fmt.Errorf("unknown LoRaWAN region %q (EU868 or US915)", name)
}
