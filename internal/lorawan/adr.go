package lorawan

import (
	"encoding/binary"
	"math"
	"time"
)

// ADRState is the network's view of a device's data rate and power,
// kept with the session.
type ADRState struct {
	// SNR holds the best SNR of each recent uplink sent with the ADR bit,
	// at the current data rate.
	SNR     []float64 `json:"snr,omitempty"`
	DR      int       `json:"dr"`
	TxPower int       `json:"tx"`
	// Pending is a LinkADRReq the device has not answered yet.
	Pending *ADRRequest `json:"pending,omitempty"`
}

// ADRRequest is a data rate and power change sent to a device.
type ADRRequest struct {
	DR      int       `json:"dr"`
	TxPower int       `json:"tx"`
	Tries   int       `json:"tries"` // uplinks since it was sent
	At      time.Time `json:"at"`
}

const (
	cidLinkADR      = 0x03
	adrDefaultSteps = 20 // uplinks of history before deciding
	adrMarginDB     = 10 // installation margin
)

// adrUplink records an uplink and, when the history says so, returns the
// LinkADRReq commands to send (5 bytes each, CID included).
func (s *Server) adrUplink(st *ADRState, r *Region, adrBit bool, dr int, freq, snr float64) []byte {
	if !adrBit {
		st.SNR = nil
		return nil
	}
	if st.Pending != nil {
		st.Pending.Tries++
		if st.Pending.Tries <= 3 {
			return nil // wait for the answer
		}
		st.Pending = nil // lost: start over
		st.SNR = nil
	}
	if dr != st.DR {
		st.DR, st.SNR = dr, nil
	}
	st.SNR = append(st.SNR, snr)
	need := s.ADRHistory
	if need <= 0 {
		need = adrDefaultSteps
	}
	if len(st.SNR) > need {
		st.SNR = st.SNR[len(st.SNR)-need:]
	}
	if len(st.SNR) < need {
		return nil
	}
	best := math.Inf(-1)
	for _, v := range st.SNR {
		best = max(best, v)
	}
	steps := int(math.Floor((best - r.requiredSNR(dr) - adrMarginDB) / 3))
	newDR, tx := dr, st.TxPower
	for ; steps > 0 && newDR < r.maxADRDR; steps-- {
		newDR++
	}
	for ; steps > 0 && tx < r.maxTxIdx; steps-- {
		tx++
	}
	for ; steps < 0 && tx > 0; steps++ {
		tx--
	}
	if newDR == dr && tx == st.TxPower {
		return nil
	}
	st.Pending = &ADRRequest{DR: newDR, TxPower: tx, At: s.Now()}
	var out []byte
	for _, b := range r.chMask(freq, dr) {
		out = append(out, cidLinkADR, byte(newDR)<<4|byte(tx))
		out = binary.LittleEndian.AppendUint16(out, b.mask)
		out = append(out, b.cntl<<4|1) // NbTrans 1
	}
	return out
}

// adrAnswer applies a device's LinkADRAns status bytes (one per request
// block; all must accept).
func adrAnswer(st *ADRState, status []byte) {
	if st.Pending == nil || len(status) == 0 {
		return
	}
	ok := true
	for _, b := range status {
		ok = ok && b&0x07 == 0x07
	}
	if ok {
		st.DR, st.TxPower = st.Pending.DR, st.Pending.TxPower
	}
	st.Pending, st.SNR = nil, nil
}
