package lorawan

import (
	"encoding/binary"
	"errors"
)

// Semtech UDP packet forwarder protocol, version 2.
const (
	gwmpVersion = 2
	pushData    = 0x00
	pushAck     = 0x01
	pullData    = 0x02
	pullResp    = 0x03
	pullAck     = 0x04
	txAck       = 0x05
)

// RXPK is one received packet as a gateway reports it.
type RXPK struct {
	Tmst uint32  `json:"tmst"`
	Time string  `json:"time,omitempty"`
	Chan int     `json:"chan"`
	RFCh int     `json:"rfch"`
	Freq float64 `json:"freq"`
	Stat int     `json:"stat"`
	Modu string  `json:"modu"`
	Datr any     `json:"datr"` // string for LoRa, number for FSK
	Codr string  `json:"codr"`
	RSSI float64 `json:"rssi"`
	LSNR float64 `json:"lsnr"`
	Size int     `json:"size"`
	Data string  `json:"data"`
}

// TXPK asks a gateway to send a packet.
type TXPK struct {
	Imme bool    `json:"imme,omitempty"`
	Tmst uint32  `json:"tmst,omitempty"`
	Freq float64 `json:"freq"`
	RFCh int     `json:"rfch"`
	Powe int     `json:"powe"`
	Modu string  `json:"modu"`
	Datr string  `json:"datr"`
	Codr string  `json:"codr"`
	IPol bool    `json:"ipol"`
	Size int     `json:"size"`
	NCRC bool    `json:"ncrc,omitempty"`
	Data string  `json:"data"`
}

type pushPayload struct {
	RXPK []RXPK         `json:"rxpk"`
	Stat map[string]any `json:"stat,omitempty"`
}

type txAckPayload struct {
	TxpkAck struct {
		Error string `json:"error"`
	} `json:"txpk_ack"`
}

// gwmpPacket is a parsed datagram from a gateway.
type gwmpPacket struct {
	token   uint16
	kind    byte
	gateway EUI
	body    []byte
}

func parseGWMP(b []byte) (gwmpPacket, error) {
	var p gwmpPacket
	if len(b) < 4 || (b[0] != 1 && b[0] != 2) {
		return p, errors.New("not a packet forwarder datagram")
	}
	p.token = binary.BigEndian.Uint16(b[1:3])
	p.kind = b[3]
	switch p.kind {
	case pushData, pullData, txAck:
		if len(b) < 12 {
			return p, errors.New("datagram too short")
		}
		copy(p.gateway[:], b[4:12])
		p.body = b[12:]
	default:
		p.body = b[4:]
	}
	return p, nil
}

func gwmpHeader(token uint16, kind byte) []byte {
	return []byte{gwmpVersion, byte(token >> 8), byte(token), kind}
}
