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

	// ADR: the fastest uplink data rate ADR moves a device to, and the
	// highest TXPower index (each step is 2 dB below the maximum).
	maxADRDR int
	maxTxIdx int
	// chMask gives the LinkADRReq channel blocks for a device heard on
	// upFreq at upDR.
	chMask func(upFreq float64, upDR int) []chBlock
	// Basic Station: the region name, frequency range and concentrator
	// setup for a sub-band (1-8, US915 only).
	stationName string
	freqRange   [2]int
	sx1301      func(subBand int) map[string]any
}

// chBlock is one LinkADRReq's channel mask and ChMaskCntl.
type chBlock struct {
	mask uint16
	cntl byte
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
	maxADRDR: 5, maxTxIdx: 7,
	// the three default channels; devices keep any others they were given
	chMask:      func(float64, int) []chBlock { return []chBlock{{mask: 0x0007, cntl: 0}} },
	stationName: "EU863", freqRange: [2]int{863000000, 870000000},
	sx1301: func(int) map[string]any {
		conf := map[string]any{
			"radio_0": map[string]any{"enable": true, "freq": 867500000},
			"radio_1": map[string]any{"enable": true, "freq": 868500000},
			"chan_Lora_std": map[string]any{"enable": true, "radio": 1, "if": -200000, "bandwidth": 250000,
				"spread_factor": 7},
			"chan_FSK": map[string]any{"enable": false},
		}
		ifs := [][2]int{{1, -400000}, {1, -200000}, {1, 0}, {0, -400000}, {0, -200000}, {0, 0}, {0, 200000}, {0, 400000}}
		for i, c := range ifs {
			conf[fmt.Sprintf("chan_multiSF_%d", i)] = map[string]any{"enable": true, "radio": c[0], "if": c[1]}
		}
		return conf
	},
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
	maxADRDR: 3, maxTxIdx: 10,
	// Keep the device on the sub-band it was heard on: eight 125 kHz
	// channels and their 500 kHz channel.
	chMask: func(f float64, dr int) []chBlock {
		sb := usSubBand(f, dr) - 1
		return []chBlock{{mask: 1 << sb, cntl: 7}, {mask: 0xFF << (8 * (sb % 2)), cntl: byte(sb / 2)}}
	},
	stationName: "US902", freqRange: [2]int{902000000, 928000000},
	sx1301: func(sb int) map[string]any {
		f0 := 902300000 + 1600000*(sb-1) // first 125 kHz channel of the sub-band
		conf := map[string]any{
			"radio_0": map[string]any{"enable": true, "freq": f0 + 400000},
			"radio_1": map[string]any{"enable": true, "freq": f0 + 1200000},
			"chan_Lora_std": map[string]any{"enable": true, "radio": 0, "if": 300000, "bandwidth": 500000,
				"spread_factor": 8},
			"chan_FSK": map[string]any{"enable": false},
		}
		for i := 0; i < 8; i++ {
			conf[fmt.Sprintf("chan_multiSF_%d", i)] = map[string]any{"enable": true, "radio": i / 4,
				"if": -400000 + 200000*(i%4)}
		}
		return conf
	},
}

// usSubBand is the US915 sub-band (1-8) of an uplink channel.
func usSubBand(f float64, dr int) int {
	if dr == 4 {
		return int(math.Round((f-903.0)/1.6)) + 1
	}
	return int(math.Round((f-902.3)/0.2))/8 + 1
}

// stationDRs is the data rate table for Basic Station: [SF, BW kHz, downlink only].
func (r *Region) stationDRs() [][3]int {
	out := make([][3]int, 16)
	up := map[int]string{}
	for datr, dr := range r.up {
		up[dr] = datr
	}
	for dr := range out {
		out[dr] = [3]int{-1, 0, 0}
		datr, dnOnly := up[dr], 0
		if datr == "" {
			datr, dnOnly = r.down[dr], 1
		}
		if sf, bw, ok := parseDatr(datr); ok {
			out[dr] = [3]int{sf, bw, dnOnly}
		}
	}
	return out
}

// parseDatr reads "SF7BW125".
func parseDatr(s string) (sf, bw int, ok bool) {
	n, err := fmt.Sscanf(s, "SF%dBW%d", &sf, &bw)
	return sf, bw, err == nil && n == 2
}

// requiredSNR is the demodulation floor of a data rate, in dB.
func (r *Region) requiredSNR(dr int) float64 {
	sf, _, ok := parseDatr(r.datrUp(dr))
	if !ok {
		return 0
	}
	return -20 + float64(12-sf)*2.5
}

func (r *Region) datrUp(dr int) string {
	for datr, d := range r.up {
		if d == dr {
			return datr
		}
	}
	return ""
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
