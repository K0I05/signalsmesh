package lorawan

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// LoRa Basic Station, LNS protocol: a gateway asks /router-info where to
// connect, then keeps a WebSocket to /traffic/<eui> for uplinks (sent as
// parsed frame fields), downlinks and time sync. Only registered gateways
// are served, as with the packet forwarder.

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096,
	CheckOrigin: func(*http.Request) bool { return true }} // gateways are not browsers

// StationHandler serves Basic Station gateways under prefix (like
// "/lns"): give gateways the URI ws(s)://<host><prefix> as their tc.uri.
// The server must be listening (Listen) first.
func (s *Server) StationHandler(prefix string) http.Handler {
	prefix = strings.TrimSuffix(prefix, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == prefix+"/router-info":
			s.routerInfo(w, r, prefix)
		case strings.HasPrefix(r.URL.Path, prefix+"/traffic/"):
			s.traffic(w, r, strings.TrimPrefix(r.URL.Path, prefix+"/traffic/"))
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *Server) routerInfo(w http.ResponseWriter, r *http.Request, prefix string) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	var req struct {
		Router json.RawMessage `json:"router"`
	}
	if ws.ReadJSON(&req) != nil {
		return
	}
	eui, err := parseRouter(req.Router)
	if err != nil {
		ws.WriteJSON(map[string]any{"router": req.Router, "error": err.Error()})
		return
	}
	known, err := s.Backend.GatewayKnown(r.Context(), eui)
	if err != nil || !known {
		s.Log.Warn("lorawan: ignoring an unregistered Basic Station", "gateway", eui.String(), "from", r.RemoteAddr)
		ws.WriteJSON(map[string]any{"router": req.Router, "error": "unknown gateway " + eui.String()})
		return
	}
	scheme := "ws"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "wss"
	}
	ws.WriteJSON(map[string]any{"router": req.Router, "muxs": "signalsmesh",
		"uri": scheme + "://" + r.Host + prefix + "/traffic/" + eui.String()})
}

// parseRouter reads a router ID: a number, an EUI ("00-11-..." or plain
// hex) or an ID6 ("1:2:3:4", "::1").
func parseRouter(raw json.RawMessage) (EUI, error) {
	var e EUI
	var n json.Number
	if json.Unmarshal(raw, &n) == nil && n != "" {
		v, err := strconv.ParseUint(n.String(), 10, 64)
		if err != nil {
			return e, errors.New("router is not a valid ID")
		}
		binary.BigEndian.PutUint64(e[:], v)
		return e, nil
	}
	var str string
	if json.Unmarshal(raw, &str) != nil {
		return e, errors.New("router is not a valid ID")
	}
	if strings.Count(str, ":") >= 1 && strings.Count(str, ":") <= 3 || strings.Contains(str, "::") {
		return parseID6(str)
	}
	return ParseEUI(str)
}

func parseID6(s string) (EUI, error) {
	var e EUI
	bad := errors.New("router is not a valid ID6")
	var left, right []string
	if i := strings.Index(s, "::"); i >= 0 {
		if l := s[:i]; l != "" {
			left = strings.Split(l, ":")
		}
		if r := s[i+2:]; r != "" {
			right = strings.Split(r, ":")
		}
	} else {
		left = strings.Split(s, ":")
		if len(left) != 4 {
			return e, bad
		}
	}
	if len(left)+len(right) > 4 {
		return e, bad
	}
	groups := append(append(left, make([]string, 4-len(left)-len(right))...), right...)
	for i, g := range groups {
		if g == "" {
			continue
		}
		v, err := strconv.ParseUint(g, 16, 16)
		if err != nil {
			return e, bad
		}
		binary.BigEndian.PutUint16(e[2*i:], uint16(v))
	}
	return e, nil
}

// stationEUI formats an EUI the way Basic Station writes it.
func stationEUI(e EUI) string {
	h := e.String()
	var b strings.Builder
	for i := 0; i < 16; i += 2 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(h[i : i+2])
	}
	return b.String()
}

type upInfo struct {
	RCtx    int64   `json:"rctx"`
	XTime   int64   `json:"xtime"`
	GPSTime int64   `json:"gpstime"`
	RSSI    float64 `json:"rssi"`
	SNR     float64 `json:"snr"`
}

type stationMsg struct {
	MsgType string `json:"msgtype"`
	// jreq and updf
	MHdr       uint8   `json:"MHdr"`
	JoinEui    string  `json:"JoinEui"`
	DevEui     string  `json:"DevEui"`
	DevNonce   uint16  `json:"DevNonce"`
	DevAddr    int32   `json:"DevAddr"`
	FCtrl      uint8   `json:"FCtrl"`
	FCnt       uint16  `json:"FCnt"`
	FOpts      string  `json:"FOpts"`
	FPort      int     `json:"FPort"`
	FRMPayload string  `json:"FRMPayload"`
	MIC        int32   `json:"MIC"`
	DR         int     `json:"DR"`
	Freq       float64 `json:"Freq"`
	UpInfo     upInfo  `json:"upinfo"`
	// dntxed
	DIID int64 `json:"diid"`
	// timesync
	TxTime float64 `json:"txtime"`
}

// phy rebuilds the radio frame from a jreq or updf message.
func (m *stationMsg) phy() ([]byte, error) {
	switch m.MsgType {
	case "jreq":
		join, err1 := ParseEUI(m.JoinEui)
		dev, err2 := ParseEUI(m.DevEui)
		if err1 != nil || err2 != nil {
			return nil, errors.New("bad EUI")
		}
		b := []byte{m.MHdr}
		b = append(b, reversed(join[:])...)
		b = append(b, reversed(dev[:])...)
		b = binary.LittleEndian.AppendUint16(b, m.DevNonce)
		return binary.LittleEndian.AppendUint32(b, uint32(m.MIC)), nil
	case "updf":
		fopts, err1 := hex.DecodeString(m.FOpts)
		payload, err2 := hex.DecodeString(m.FRMPayload)
		if err1 != nil || err2 != nil || len(fopts) > 15 {
			return nil, errors.New("bad frame fields")
		}
		b := []byte{m.MHdr}
		b = binary.LittleEndian.AppendUint32(b, uint32(m.DevAddr))
		b = append(b, m.FCtrl&0xF0|byte(len(fopts)))
		b = binary.LittleEndian.AppendUint16(b, m.FCnt)
		b = append(b, fopts...)
		if m.FPort >= 0 {
			b = append(b, byte(m.FPort))
			b = append(b, payload...)
		}
		return binary.LittleEndian.AppendUint32(b, uint32(m.MIC)), nil
	}
	return nil, errors.New("not an uplink")
}

// stationLink is a connected Basic Station.
type stationLink struct {
	ws *websocket.Conn
	mu sync.Mutex // one writer at a time
}

func (l *stationLink) write(v any) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return l.ws.WriteJSON(v)
}

func (l *stationLink) classA(s *Server, r rx, phy []byte, delay time.Duration, job *txJob) {
	freq, dr := s.Region.RX1(r.pk.Freq, r.dr)
	sess := job.session
	diid := s.track(job, delay+5*time.Second)
	err := l.write(map[string]any{"msgtype": "dnmsg", "DevEui": stationEUI(sess.DevEUI), "dC": 0,
		"diid": diid, "pdu": hex.EncodeToString(phy), "RxDelay": int(delay / time.Second),
		"RX1DR": dr, "RX1Freq": int(freq*1e6 + 0.5), "RX2DR": s.Region.RX2DR,
		"RX2Freq": int(s.Region.RX2Freq*1e6 + 0.5), "priority": 0, "xtime": r.xtime, "rctx": r.rctx})
	if err != nil {
		s.txResult(diid, err.Error())
	}
}

func (l *stationLink) classC(s *Server, eui EUI, phy []byte, job *txJob) {
	diid := s.track(job, 10*time.Second)
	err := l.write(map[string]any{"msgtype": "dnmsg", "DevEui": stationEUI(eui), "dC": 2, "diid": diid,
		"pdu": hex.EncodeToString(phy), "RX2DR": s.Region.RX2DR, "RX2Freq": int(s.Region.RX2Freq*1e6 + 0.5),
		"priority": 0})
	if err != nil {
		s.txResult(diid, err.Error())
	}
}

var gpsEpoch = time.Date(1980, 1, 6, 0, 0, 0, 0, time.UTC)

func (s *Server) traffic(w http.ResponseWriter, r *http.Request, id string) {
	eui, err := ParseEUI(id)
	if err != nil {
		http.Error(w, "bad gateway EUI", http.StatusBadRequest)
		return
	}
	known, err := s.Backend.GatewayKnown(r.Context(), eui)
	if err != nil || !known {
		http.Error(w, "unknown gateway", http.StatusForbidden)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	link := &stationLink{ws: ws}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.gateways[eui] = link
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.gateways[eui] == link {
			delete(s.gateways, eui)
		}
		s.mu.Unlock()
	}()
	s.Backend.GatewaySeen(context.Background(), eui, "station:"+r.RemoteAddr)
	s.Log.Info("lorawan: Basic Station connected", "gateway", eui.String(), "from", r.RemoteAddr)

	go func() { // end the read loop when the server stops
		select {
		case <-s.stop:
			ws.Close()
		case <-r.Context().Done():
		}
	}()
	for {
		var m stationMsg
		m.FPort = -1
		if err := ws.ReadJSON(&m); err != nil {
			return
		}
		switch m.MsgType {
		case "version":
			link.write(s.routerConfig())
		case "jreq", "updf":
			phy, err := m.phy()
			if err != nil {
				continue
			}
			datr := s.Region.datrUp(m.DR)
			s.receivedFrame(phy, rx{gw: eui, dr: m.DR, rctx: m.UpInfo.RCtx, xtime: m.UpInfo.XTime,
				pk: RXPK{Freq: m.Freq / 1e6, RSSI: m.UpInfo.RSSI, LSNR: m.UpInfo.SNR, Stat: 1, Modu: "LORA", Datr: datr}})
			s.Backend.GatewaySeen(context.Background(), eui, "station:"+r.RemoteAddr)
		case "dntxed":
			s.txResult(uint16(m.DIID), "")
		case "timesync":
			link.write(map[string]any{"msgtype": "timesync", "txtime": m.TxTime,
				"gpstime": s.Now().Sub(gpsEpoch).Microseconds() + 18_000_000})
		}
	}
}

// routerConfig is the radio setup sent to a station after it says hello.
func (s *Server) routerConfig() map[string]any {
	return map[string]any{
		"msgtype":     "router_config",
		"NetID":       nil, // no filtering: the server decides
		"JoinEui":     nil,
		"region":      s.Region.stationName,
		"hwspec":      "sx1301/1",
		"freq_range":  s.Region.freqRange,
		"DRs":         s.Region.stationDRs(),
		"sx1301_conf": []map[string]any{s.Region.sx1301(s.SubBand)},
		"nocca":       true,
		"nodc":        true,
		"nodwell":     true,
	}
}
