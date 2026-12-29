package lorawan

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Message types (MHDR bits 7-5).
const (
	JoinRequest         = 0
	JoinAccept          = 1
	UnconfirmedDataUp   = 2
	UnconfirmedDataDown = 3
	ConfirmedDataUp     = 4
	ConfirmedDataDown   = 5
	Proprietary         = 7
)

// JoinReq is a parsed join request.
type JoinReq struct {
	JoinEUI  EUI
	DevEUI   EUI
	DevNonce uint16
	MIC      [4]byte
}

// ParseJoinRequest reads a 23-byte join request.
func ParseJoinRequest(phy []byte) (*JoinReq, error) {
	if len(phy) != 23 || phy[0]>>5 != JoinRequest {
		return nil, errors.New("lorawan: not a join request")
	}
	var j JoinReq
	copy(j.JoinEUI[:], reversed(phy[1:9]))
	copy(j.DevEUI[:], reversed(phy[9:17]))
	j.DevNonce = binary.LittleEndian.Uint16(phy[17:19])
	copy(j.MIC[:], phy[19:23])
	return &j, nil
}

// ValidMIC checks the request against the device's AppKey.
func (j *JoinReq) ValidMIC(phy []byte, appKey Key) bool {
	return joinMIC(appKey, phy[:19]) == j.MIC
}

// Data is a parsed data frame.
type Data struct {
	MType   int
	DevAddr DevAddr
	ADR     bool
	ADRACK  bool // ADRACKReq: the device wants to hear from the network
	ACK     bool
	FOpts   []byte
	FCnt16  uint16
	FPort   *int
	Payload []byte // still encrypted
	MIC     [4]byte
	raw     []byte
}

// Confirmed reports whether the device asked for an acknowledgement.
func (d *Data) Confirmed() bool { return d.MType == ConfirmedDataUp }

// ParseData reads an uplink data frame.
func ParseData(phy []byte) (*Data, error) {
	if len(phy) < 12 {
		return nil, errors.New("lorawan: frame too short")
	}
	mt := int(phy[0] >> 5)
	if mt != UnconfirmedDataUp && mt != ConfirmedDataUp {
		return nil, fmt.Errorf("lorawan: message type %d is not an uplink", mt)
	}
	if phy[0]&0x03 != 0 {
		return nil, errors.New("lorawan: unsupported major version")
	}
	d := &Data{MType: mt, raw: phy}
	copy(d.DevAddr[:], reversed(phy[1:5]))
	fctrl := phy[5]
	d.ADR = fctrl&0x80 != 0
	d.ADRACK = fctrl&0x40 != 0
	d.ACK = fctrl&0x20 != 0
	foptsLen := int(fctrl & 0x0F)
	d.FCnt16 = binary.LittleEndian.Uint16(phy[6:8])
	body := phy[8 : len(phy)-4]
	if len(body) < foptsLen {
		return nil, errors.New("lorawan: options run past the frame")
	}
	d.FOpts = body[:foptsLen]
	body = body[foptsLen:]
	if len(body) > 0 {
		port := int(body[0])
		d.FPort = &port
		d.Payload = body[1:]
		if port == 0 && foptsLen > 0 {
			return nil, errors.New("lorawan: MAC commands in both options and port 0")
		}
	}
	copy(d.MIC[:], phy[len(phy)-4:])
	return d, nil
}

// FullFCnt extends the 16-bit counter on the air using the last counter
// seen (-1 before the first frame of a session).
func FullFCnt(wire uint16, last int64) uint32 {
	if last < 0 {
		return uint32(wire)
	}
	c := uint32(last)&0xFFFF0000 | uint32(wire)
	if int64(c) < last {
		c += 0x10000
	}
	return c
}

// Check verifies the MIC with the full counter.
func (d *Data) Check(nwkSKey Key, fcnt uint32) bool {
	return dataMIC(nwkSKey, dirUp, d.DevAddr, fcnt, d.raw[:len(d.raw)-4]) == d.MIC
}

// Decrypt returns FRMPayload in the clear (port 0 uses the NwkSKey).
func (d *Data) Decrypt(nwkSKey, appSKey Key, fcnt uint32) []byte {
	if d.FPort == nil || len(d.Payload) == 0 {
		return nil
	}
	k := appSKey
	if *d.FPort == 0 {
		k = nwkSKey
	}
	return cryptPayload(k, dirUp, d.DevAddr, fcnt, d.Payload)
}

// Downlink is a data frame for a device.
type Downlink struct {
	Confirmed bool
	ACK       bool
	FPending  bool
	FOpts     []byte // MAC command answers, at most 15 bytes
	FPort     int    // 1-223; 0 with Payload means MAC commands
	Payload   []byte // in the clear
}

// buildDownlink encrypts and signs a downlink.
func buildDownlink(dl Downlink, addr DevAddr, fcnt uint32, nwkSKey, appSKey Key) ([]byte, error) {
	if len(dl.FOpts) > 15 {
		return nil, errors.New("lorawan: too many MAC answers")
	}
	mt := byte(UnconfirmedDataDown)
	if dl.Confirmed {
		mt = ConfirmedDataDown
	}
	phy := []byte{mt << 5}
	phy = append(phy, reversed(addr[:])...)
	fctrl := byte(len(dl.FOpts))
	if dl.ACK {
		fctrl |= 0x20
	}
	if dl.FPending {
		fctrl |= 0x10
	}
	phy = append(phy, fctrl, byte(fcnt), byte(fcnt>>8))
	phy = append(phy, dl.FOpts...)
	if len(dl.Payload) > 0 || dl.FPort > 0 {
		if dl.FPort < 0 || dl.FPort > 223 {
			return nil, errors.New("lorawan: port must be 1 to 223")
		}
		k := appSKey
		if dl.FPort == 0 {
			k = nwkSKey
		}
		phy = append(phy, byte(dl.FPort))
		phy = append(phy, cryptPayload(k, dirDown, addr, fcnt, dl.Payload)...)
	}
	mic := dataMIC(nwkSKey, dirDown, addr, fcnt, phy)
	return append(phy, mic[:]...), nil
}

// buildJoinAccept makes an encrypted join accept.
func buildJoinAccept(appKey Key, joinNonce, netID [3]byte, addr DevAddr, rx1DROffset, rx2DR byte, rxDelay byte) []byte {
	plain := []byte{JoinAccept << 5}
	plain = append(plain, joinNonce[:]...)
	plain = append(plain, netID[:]...)
	plain = append(plain, reversed(addr[:])...)
	plain = append(plain, rx1DROffset<<4|rx2DR&0x0F, rxDelay)
	mic := joinMIC(appKey, plain)
	plain = append(plain, mic[:]...)
	return append([]byte{plain[0]}, encryptJoinAccept(appKey, plain[1:])...)
}

// ---- MAC commands ----

const (
	cidLinkCheck  = 0x02
	cidDeviceTime = 0x0D
)

// macCmd is one MAC command from a device.
type macCmd struct {
	cid  byte
	data []byte
}

// macCommands splits an uplink's MAC payload into commands. An unknown
// command stops the scan, since its length is unknown.
func macCommands(b []byte) []macCmd {
	sizes := map[byte]int{ // uplink payload sizes, after the CID
		0x02: 0, 0x03: 1, 0x04: 0, 0x05: 1, 0x06: 2, 0x07: 1, 0x08: 0, 0x09: 0, 0x0A: 1, 0x0B: 1, 0x0D: 0,
	}
	var out []macCmd
	for len(b) > 0 {
		n, ok := sizes[b[0]]
		if !ok || len(b) < 1+n {
			break
		}
		out = append(out, macCmd{cid: b[0], data: b[1 : 1+n]})
		b = b[1+n:]
	}
	return out
}
