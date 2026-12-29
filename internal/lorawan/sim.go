package lorawan

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// SimDevice is the device side of LoRaWAN, for tests and for trying the
// server without radio hardware.
type SimDevice struct {
	DevEUI   EUI
	JoinEUI  EUI
	AppKey   Key
	DevAddr  DevAddr
	NwkSKey  Key
	AppSKey  Key
	FCntUp   uint32
	FCntDown uint32
	// ADR sets the ADR bit on uplinks (the network may then change the
	// device's data rate and power).
	ADR      bool
	devNonce uint16
	// JoinNonce of the last join accept. Like a strict LoRaWAN 1.0.4
	// device, AcceptJoin refuses one that is not higher.
	JoinNonce uint32
}

// JoinRequest makes the next join request.
func (d *SimDevice) JoinRequest() []byte {
	d.devNonce = binary.LittleEndian.Uint16(random(2))
	phy := []byte{JoinRequest << 5}
	phy = append(phy, reversed(d.JoinEUI[:])...)
	phy = append(phy, reversed(d.DevEUI[:])...)
	phy = binary.LittleEndian.AppendUint16(phy, d.devNonce)
	mic := joinMIC(d.AppKey, phy)
	return append(phy, mic[:]...)
}

// AcceptJoin reads a join accept and sets up the session.
func (d *SimDevice) AcceptJoin(phy []byte) error {
	if len(phy) != 17 && len(phy) != 33 || phy[0]>>5 != JoinAccept {
		return errors.New("not a join accept")
	}
	plain := append([]byte{phy[0]}, decryptJoinAccept(d.AppKey, phy[1:])...)
	n := len(plain)
	if joinMIC(d.AppKey, plain[:n-4]) != [4]byte(plain[n-4:]) {
		return errors.New("join accept MIC does not match")
	}
	var joinNonce, netID [3]byte
	copy(joinNonce[:], plain[1:4])
	copy(netID[:], plain[4:7])
	n24 := uint32(joinNonce[0]) | uint32(joinNonce[1])<<8 | uint32(joinNonce[2])<<16
	if n24 <= d.JoinNonce {
		return fmt.Errorf("JoinNonce %d is not higher than the last one, %d", n24, d.JoinNonce)
	}
	d.JoinNonce = n24
	copy(d.DevAddr[:], reversed(plain[7:11]))
	d.NwkSKey, d.AppSKey = sessionKeys(d.AppKey, joinNonce, netID, d.devNonce)
	d.FCntUp, d.FCntDown = 0, 0
	return nil
}

// Uplink makes a data frame and advances the counter. Port 0 is not
// allowed here; MAC commands go in fopts.
func (d *SimDevice) Uplink(port int, payload []byte, confirmed bool, fopts []byte) []byte {
	mt := byte(UnconfirmedDataUp)
	if confirmed {
		mt = ConfirmedDataUp
	}
	phy := []byte{mt << 5}
	phy = append(phy, reversed(d.DevAddr[:])...)
	fctrl := byte(len(fopts))
	if d.ADR {
		fctrl |= 0x80
	}
	phy = append(phy, fctrl, byte(d.FCntUp), byte(d.FCntUp>>8))
	phy = append(phy, fopts...)
	if port > 0 {
		phy = append(phy, byte(port))
		phy = append(phy, cryptPayload(d.AppSKey, dirUp, d.DevAddr, d.FCntUp, payload)...)
	}
	mic := dataMIC(d.NwkSKey, dirUp, d.DevAddr, d.FCntUp, phy)
	d.FCntUp++
	return append(phy, mic[:]...)
}

// Received is a downlink as the device reads it.
type Received struct {
	Confirmed bool
	ACK       bool
	FOpts     []byte
	FPort     int
	Payload   []byte
	FCnt      uint32
}

// Downlink checks and decrypts a downlink frame.
func (d *SimDevice) Downlink(phy []byte) (*Received, error) {
	if len(phy) < 12 {
		return nil, errors.New("frame too short")
	}
	mt := phy[0] >> 5
	if mt != UnconfirmedDataDown && mt != ConfirmedDataDown {
		return nil, fmt.Errorf("message type %d is not a downlink", mt)
	}
	var addr DevAddr
	copy(addr[:], reversed(phy[1:5]))
	if addr != d.DevAddr {
		return nil, errors.New("not for this device")
	}
	fcnt := FullFCnt(binary.LittleEndian.Uint16(phy[6:8]), int64(d.FCntDown)-1)
	if dataMIC(d.NwkSKey, dirDown, addr, fcnt, phy[:len(phy)-4]) != [4]byte(phy[len(phy)-4:]) {
		return nil, errors.New("downlink MIC does not match")
	}
	r := &Received{Confirmed: mt == ConfirmedDataDown, ACK: phy[5]&0x20 != 0, FCnt: fcnt}
	n := int(phy[5] & 0x0F)
	body := phy[8 : len(phy)-4]
	r.FOpts = body[:n]
	body = body[n:]
	if len(body) > 0 {
		r.FPort = int(body[0])
		k := d.AppSKey
		if r.FPort == 0 {
			k = d.NwkSKey
		}
		r.Payload = cryptPayload(k, dirDown, addr, fcnt, body[1:])
	}
	d.FCntDown = fcnt + 1
	return r, nil
}

// SimGateway is a packet forwarder that talks to a server over UDP.
type SimGateway struct {
	EUI  EUI
	conn *net.UDPConn
	// TX gets every packet the server asks the gateway to send.
	TX     chan TXPK
	mu     sync.Mutex
	refuse func(TXPK) string
	tmst   uint32
	stop   chan struct{}
	wg     sync.WaitGroup
}

// DialGateway connects a simulated gateway to server (host:port) and
// opens the downlink path.
func DialGateway(eui EUI, server string) (*SimGateway, error) {
	raddr, err := net.ResolveUDPAddr("udp", server)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return nil, err
	}
	g := &SimGateway{EUI: eui, conn: conn, TX: make(chan TXPK, 16), tmst: 1_000_000, stop: make(chan struct{})}
	g.wg.Add(2)
	go g.read()
	go func() { // keepalive
		defer g.wg.Done()
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			g.pull()
			select {
			case <-g.stop:
				return
			case <-t.C:
			}
		}
	}()
	return g, nil
}

func (g *SimGateway) header(kind byte) []byte {
	b := gwmpHeader(binary.BigEndian.Uint16(random(2)), kind)
	return append(b, g.EUI[:]...)
}

func (g *SimGateway) pull() { g.conn.Write(g.header(pullData)) }

func (g *SimGateway) read() {
	defer g.wg.Done()
	buf := make([]byte, 65535)
	for {
		n, err := g.conn.Read(buf)
		if err != nil {
			return
		}
		p, err := parseGWMP(buf[:n])
		if err != nil || p.kind != pullResp {
			continue
		}
		var body struct {
			TXPK TXPK `json:"txpk"`
		}
		if json.Unmarshal(p.body, &body) != nil {
			continue
		}
		errText := "NONE"
		g.mu.Lock()
		refuse := g.refuse
		g.mu.Unlock()
		if refuse != nil {
			if e := refuse(body.TXPK); e != "" {
				errText = e
			}
		}
		ack, _ := json.Marshal(map[string]any{"txpk_ack": map[string]string{"error": errText}})
		g.conn.Write(append(append(gwmpHeader(p.token, txAck), g.EUI[:]...), ack...))
		if errText == "NONE" {
			select {
			case g.TX <- body.TXPK:
			default:
			}
		}
	}
}

// SetRefuse makes the gateway refuse transmissions for which fn returns
// an error name (like "TOO_LATE"), to try the RX2 fallback. nil accepts all.
func (g *SimGateway) SetRefuse(fn func(TXPK) string) {
	g.mu.Lock()
	g.refuse = fn
	g.mu.Unlock()
}

// Send reports a received packet to the server and returns its tmst.
func (g *SimGateway) Send(phy []byte, freq float64, datr string, rssi, snr float64) uint32 {
	g.mu.Lock()
	g.tmst += 5_000_000
	tmst := g.tmst
	g.mu.Unlock()
	body, _ := json.Marshal(pushPayload{RXPK: []RXPK{{Tmst: tmst, Chan: 0, Freq: freq, Stat: 1, Modu: "LORA",
		Datr: datr, Codr: "4/5", RSSI: rssi, LSNR: snr, Size: len(phy), Data: base64.StdEncoding.EncodeToString(phy)}}})
	g.conn.Write(append(g.header(pushData), body...))
	return tmst
}

// Close disconnects the gateway.
func (g *SimGateway) Close() {
	close(g.stop)
	g.conn.Close()
	g.wg.Wait()
}

// Decode returns the PHYPayload of a TXPK.
func (t TXPK) Decode() []byte {
	b, _ := base64.StdEncoding.DecodeString(t.Data)
	return b
}
