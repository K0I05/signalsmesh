package lorawan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"sync"
	"time"
)

// Session is a device's identity and, once joined (or for ABP), its
// network session.
type Session struct {
	Ref      string // the caller's device ID
	DevEUI   EUI
	JoinEUI  EUI
	AppKey   *Key // nil for ABP devices
	DevAddr  DevAddr
	NwkSKey  Key
	AppSKey  Key
	Active   bool  // has a session (joined, or ABP)
	FCntUp   int64 // last uplink counter seen; -1 before the first
	FCntDown uint32
	// DevNonces already used in joins; a repeat is a replay.
	DevNonces []uint16
	// JoinNonce of the last join accept; it counts up with every join.
	JoinNonce uint32
	// RelaxFCnt accepts an uplink counter that went back to a low value
	// (ABP devices that lose their counters on reboot). It weakens replay
	// protection, so it is off unless asked for.
	RelaxFCnt bool
	// Class is "A" (the default) or "C" (always listening: downlinks go
	// out as soon as they are queued).
	Class string
	// ADR is the network's data rate and power state for the device.
	ADR ADRState
	// LastGateway heard the device most recently (Class C downlinks go
	// through it).
	LastGateway EUI
	// Data is for the backend's own use (the server copies it along).
	Data any
}

// Uplink is a decrypted uplink for the application.
type Uplink struct {
	DevEUI    EUI
	DevAddr   DevAddr
	FCnt      uint32
	FPort     int // 0 when the frame carried no application data
	Payload   []byte
	Confirmed bool
	RSSI      float64
	SNR       float64
	Freq      float64
	DR        int
	Gateway   EUI
	Gateways  int // how many gateways heard it
	Time      time.Time
}

// Queued is a downlink waiting for a device's next receive window.
type Queued struct {
	ID        string
	FPort     int
	Payload   []byte
	Confirmed bool
}

// Backend is where devices, gateways and application data live.
type Backend interface {
	ByDevEUI(ctx context.Context, eui EUI) (*Session, error) // nil, nil when unknown
	ByDevAddr(ctx context.Context, addr DevAddr) ([]*Session, error)
	Save(ctx context.Context, s *Session) error
	GatewayKnown(ctx context.Context, eui EUI) (bool, error)
	GatewaySeen(ctx context.Context, eui EUI, addr string)
	Joined(ctx context.Context, s *Session)
	Uplink(ctx context.Context, s *Session, u *Uplink)
	NextDownlink(ctx context.Context, s *Session) (*Queued, error) // nil, nil when none
	DownlinkDone(ctx context.Context, s *Session, id string, err error)
}

// Claimer is implemented by backends shared by several servers: Claim
// reports whether this server is the first to see a radio frame (by its
// hash), so that a frame heard through gateways on different servers is
// handled once.
type Claimer interface {
	Claim(ctx context.Context, hash [32]byte) (bool, error)
}

// ClassCSource is implemented by backends with Class C devices: it lists
// the devices that have a downlink waiting.
type ClassCSource interface {
	ClassCPending(ctx context.Context) ([]EUI, error)
}

// Server is the network server.
type Server struct {
	Region  *Region
	NetID   [3]byte
	Backend Backend
	Log     *slog.Logger
	// Dedup is how long copies of one uplink from several gateways are
	// collected before the best one is used. Default 200ms.
	Dedup time.Duration
	// Now is the clock (tests replace it).
	Now func() time.Time
	// ADRHistory is how many uplinks ADR looks at before changing a
	// device's data rate. Default 20.
	ADRHistory int
	// SubBand is the US915 sub-band (1-8) Basic Station gateways are set
	// up for. Default 2 (channels 8-15 and 65).
	SubBand int
	// ClassCEvery is how often queued Class C downlinks are looked for.
	// Default 1s.
	ClassCEvery time.Duration

	conn *net.UDPConn
	wg   sync.WaitGroup
	stop chan struct{}

	mu       sync.Mutex
	gateways map[EUI]gwLink // where to send downlinks (PULL_DATA or a Basic Station connection)
	unknown  map[EUI]bool   // unregistered gateways already logged
	groups   map[string]*rxGroup
	devLocks map[EUI]*sync.Mutex
	tx       map[uint16]*txJob // by token, until the gateway answers
	awaitAck map[EUI]string    // confirmed downlink waiting for the device's ACK
	closing  bool
}

const (
	rx1Delay  = time.Second     // RECEIVE_DELAY1 (sent as RxDelay 1 in join accepts)
	joinDelay = 5 * time.Second // JOIN_ACCEPT_DELAY1

	maxJoinNonce = 1<<24 - 1 // 24 bits on the air
)

type rxGroup struct {
	phy  []byte
	rx   []rx
	when time.Time
}

type rx struct {
	gw  EUI
	pk  RXPK
	dr  int
	got time.Time
	// Basic Station's radio context and time of the uplink
	rctx, xtime int64
}

type txJob struct {
	gw       EUI
	rx2      *TXPK // retried here if RX1 fails (UDP gateways)
	session  *Session
	queued   string // queued downlink ID to report on, if any
	confirm  bool   // the queued downlink waits for the device's ACK
	silentOK bool   // no answer from the gateway counts as sent
	timer    *time.Timer
}

// Listen starts serving gateways on addr (":1700" is the usual port).
func (s *Server) Listen(addr string) error {
	if s.Region == nil || s.Backend == nil {
		return errors.New("lorawan: region and backend are required")
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.Dedup <= 0 {
		s.Dedup = 200 * time.Millisecond
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.SubBand < 1 || s.SubBand > 8 {
		s.SubBand = 2
	}
	if s.ClassCEvery <= 0 {
		s.ClassCEvery = time.Second
	}
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", ua)
	if err != nil {
		return err
	}
	s.conn = conn
	s.stop = make(chan struct{})
	s.gateways = map[EUI]gwLink{}
	s.unknown = map[EUI]bool{}
	s.groups = map[string]*rxGroup{}
	s.devLocks = map[EUI]*sync.Mutex{}
	s.tx = map[uint16]*txJob{}
	s.awaitAck = map[EUI]string{}
	s.wg.Add(2)
	go s.read()
	go s.classCLoop()
	return nil
}

// Addr is the UDP address gateways send to.
func (s *Server) Addr() string { return s.conn.LocalAddr().String() }

// Close stops the server.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	close(s.stop)
	err := s.conn.Close()
	s.wg.Wait()
	return err
}

func (s *Server) read() {
	defer s.wg.Done()
	buf := make([]byte, 65535)
	for {
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		p, err := parseGWMP(append([]byte(nil), buf[:n]...))
		if err != nil {
			continue
		}
		s.handleGateway(p, from)
	}
}

func (s *Server) handleGateway(p gwmpPacket, from *net.UDPAddr) {
	ctx := context.Background()
	switch p.kind {
	case pushData:
		s.conn.WriteToUDP(gwmpHeader(p.token, pushAck), from)
		if !s.allowed(ctx, p.gateway, from) {
			return
		}
		var body pushPayload
		if json.Unmarshal(p.body, &body) != nil {
			return
		}
		for _, pk := range body.RXPK {
			s.received(p.gateway, pk)
		}
	case pullData:
		s.conn.WriteToUDP(gwmpHeader(p.token, pullAck), from)
		if !s.allowed(ctx, p.gateway, from) {
			return
		}
		s.mu.Lock()
		s.gateways[p.gateway] = &udpLink{addr: from}
		s.mu.Unlock()
	case txAck:
		var body txAckPayload
		json.Unmarshal(p.body, &body)
		s.txResult(p.token, body.TxpkAck.Error)
	}
}

// allowed admits registered gateways only, so the server is not an open
// relay for anyone's packet forwarder.
func (s *Server) allowed(ctx context.Context, gw EUI, from *net.UDPAddr) bool {
	ok, err := s.Backend.GatewayKnown(ctx, gw)
	if err != nil || !ok {
		s.mu.Lock()
		first := !s.unknown[gw]
		s.unknown[gw] = true
		s.mu.Unlock()
		if first {
			s.Log.Warn("lorawan: ignoring an unregistered gateway", "gateway", gw.String(), "from", from.String())
		}
		return false
	}
	s.Backend.GatewaySeen(ctx, gw, from.String())
	return true
}

func (s *Server) received(gw EUI, pk RXPK) {
	if pk.Stat != 1 || pk.Modu != "LORA" {
		return // bad CRC, or FSK
	}
	datr, _ := pk.Datr.(string)
	dr, ok := s.Region.UplinkDR(datr)
	if !ok {
		return
	}
	phy, err := base64.StdEncoding.DecodeString(pk.Data)
	if err != nil {
		return
	}
	s.receivedFrame(phy, rx{gw: gw, pk: pk, dr: dr})
}

// receivedFrame collects copies of a frame from several gateways.
func (s *Server) receivedFrame(phy []byte, r rx) {
	if len(phy) < 12 {
		return
	}
	key := string(phy)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	g, ok := s.groups[key]
	if !ok {
		g = &rxGroup{phy: phy, when: s.Now()}
		s.groups[key] = g
		s.wg.Add(1)
		time.AfterFunc(s.Dedup, func() {
			defer s.wg.Done()
			s.mu.Lock()
			delete(s.groups, key)
			s.mu.Unlock()
			s.process(g)
		})
	}
	r.got = s.Now()
	g.rx = append(g.rx, r)
}

// best picks the copy with the best signal, for the downlink path.
func (g *rxGroup) best() rx {
	sort.SliceStable(g.rx, func(i, j int) bool {
		if g.rx[i].pk.LSNR != g.rx[j].pk.LSNR {
			return g.rx[i].pk.LSNR > g.rx[j].pk.LSNR
		}
		return g.rx[i].pk.RSSI > g.rx[j].pk.RSSI
	})
	return g.rx[0]
}

func (s *Server) lock(eui EUI) func() {
	s.mu.Lock()
	l, ok := s.devLocks[eui]
	if !ok {
		l = &sync.Mutex{}
		s.devLocks[eui] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (s *Server) process(g *rxGroup) {
	ctx := context.Background()
	if c, ok := s.Backend.(Claimer); ok {
		won, err := c.Claim(ctx, sha256.Sum256(g.phy))
		if err == nil && !won {
			s.Log.Debug("lorawan: frame handled by another server")
			return
		}
	}
	switch g.phy[0] >> 5 {
	case JoinRequest:
		s.join(ctx, g)
	case UnconfirmedDataUp, ConfirmedDataUp:
		s.data(ctx, g)
	}
}

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func (s *Server) join(ctx context.Context, g *rxGroup) {
	jr, err := ParseJoinRequest(g.phy)
	if err != nil {
		return
	}
	defer s.lock(jr.DevEUI)()
	sess, err := s.Backend.ByDevEUI(ctx, jr.DevEUI)
	if err != nil || sess == nil || sess.AppKey == nil {
		s.Log.Debug("lorawan: join from an unknown device", "devEUI", jr.DevEUI.String())
		return
	}
	if sess.JoinEUI != (EUI{}) && sess.JoinEUI != jr.JoinEUI {
		s.Log.Warn("lorawan: join with the wrong JoinEUI", "devEUI", jr.DevEUI.String(), "joinEUI", jr.JoinEUI.String())
		return
	}
	if !jr.ValidMIC(g.phy, *sess.AppKey) {
		s.Log.Warn("lorawan: join with a bad MIC (wrong AppKey?)", "devEUI", jr.DevEUI.String())
		return
	}
	for _, n := range sess.DevNonces {
		if n == jr.DevNonce {
			s.Log.Warn("lorawan: replayed join ignored", "devEUI", jr.DevEUI.String(), "devNonce", n)
			return
		}
	}
	sess.JoinNonce++
	if sess.JoinNonce > maxJoinNonce {
		s.Log.Warn("lorawan: JoinNonces used up, starting over; a strict device needs a new AppKey", "devEUI", jr.DevEUI.String())
		sess.JoinNonce = 1
	}
	joinNonce := [3]byte{byte(sess.JoinNonce), byte(sess.JoinNonce >> 8), byte(sess.JoinNonce >> 16)}
	var addr DevAddr
	copy(addr[:], random(4))
	// Type 0 NetID: the top 7 bits of the address carry the NwkID.
	addr[0] = s.NetID[2]&0x7F<<1 | addr[0]&0x01
	sess.DevAddr = addr
	sess.NwkSKey, sess.AppSKey = sessionKeys(*sess.AppKey, joinNonce, s.NetID, jr.DevNonce)
	sess.Active = true
	sess.FCntUp = -1
	sess.FCntDown = 0
	sess.ADR = ADRState{}
	sess.LastGateway = g.best().gw
	sess.DevNonces = append(sess.DevNonces, jr.DevNonce)
	if len(sess.DevNonces) > 1000 {
		sess.DevNonces = sess.DevNonces[len(sess.DevNonces)-1000:]
	}
	if err := s.Backend.Save(ctx, sess); err != nil {
		s.Log.Error("lorawan: could not save a session", "devEUI", jr.DevEUI.String(), "err", err)
		return
	}
	accept := buildJoinAccept(*sess.AppKey, joinNonce, s.NetID, addr, 0, byte(s.Region.RX2DR), 1)
	best := g.best()
	s.send(best, accept, joinDelay, sess, nil)
	s.Log.Info("lorawan: device joined", "devEUI", jr.DevEUI.String(), "devAddr", addr.String())
	s.Backend.Joined(ctx, sess)
}

func (s *Server) data(ctx context.Context, g *rxGroup) {
	d, err := ParseData(g.phy)
	if err != nil {
		return
	}
	cands, err := s.Backend.ByDevAddr(ctx, d.DevAddr)
	if err != nil {
		return
	}
	var sess *Session
	var fcnt uint32
	for _, c := range cands {
		if !c.Active {
			continue
		}
		f := FullFCnt(d.FCnt16, c.FCntUp)
		if d.Check(c.NwkSKey, f) {
			sess, fcnt = c, f
			break
		}
		if c.RelaxFCnt && d.Check(c.NwkSKey, uint32(d.FCnt16)) {
			sess, fcnt = c, uint32(d.FCnt16)
			break
		}
	}
	if sess == nil {
		s.Log.Debug("lorawan: uplink from an unknown session", "devAddr", d.DevAddr.String())
		return
	}
	defer s.lock(sess.DevEUI)()
	// Read it again under the lock: another copy may have moved the counter.
	if fresh, err := s.Backend.ByDevEUI(ctx, sess.DevEUI); err == nil && fresh != nil && fresh.DevAddr == sess.DevAddr {
		sess = fresh
	}
	retry := false
	if sess.FCntUp >= 0 && int64(fcnt) <= sess.FCntUp {
		switch {
		case int64(fcnt) == sess.FCntUp && d.Confirmed():
			retry = true // the device missed our ACK: send it again, don't deliver twice
		case sess.RelaxFCnt && fcnt < 16:
			// counter reset (ABP device rebooted)
		default:
			s.Log.Debug("lorawan: replayed or late uplink dropped", "devEUI", sess.DevEUI.String(), "fcnt", fcnt)
			return
		}
	}
	best := g.best()
	sess.FCntUp = int64(fcnt)
	sess.LastGateway = best.gw

	// A confirmed downlink sent last time is settled by this uplink.
	s.mu.Lock()
	waiting, hasWaiting := s.awaitAck[sess.DevEUI]
	delete(s.awaitAck, sess.DevEUI)
	s.mu.Unlock()
	if hasWaiting {
		var ackErr error
		if !d.ACK {
			ackErr = errors.New("the device did not acknowledge the downlink")
		}
		s.Backend.DownlinkDone(ctx, sess, waiting, ackErr)
	}

	plain := d.Decrypt(sess.NwkSKey, sess.AppSKey, fcnt)
	macIn := d.FOpts
	port := 0
	if d.FPort != nil {
		port = *d.FPort
		if port == 0 {
			macIn = plain
		}
	}
	var answers []byte
	var adrStatus []byte
	for _, cmd := range macCommands(macIn) {
		switch cmd.cid {
		case cidLinkADR:
			adrStatus = append(adrStatus, cmd.data[0])
		case cidLinkCheck:
			margin := best.pk.LSNR + 20 // dB above the SF12 demodulation floor, roughly
			if margin < 0 {
				margin = 0
			}
			answers = append(answers, cidLinkCheck, byte(min(margin, 254)), byte(min(len(g.rx), 255)))
		case cidDeviceTime:
			gps := best.got.Sub(time.Date(1980, 1, 6, 0, 0, 0, 0, time.UTC)) + 18*time.Second // leap seconds since 1980
			secs := uint32(gps / time.Second)
			frac := byte((gps % time.Second) * 256 / time.Second)
			answers = append(answers, cidDeviceTime)
			answers = binary.LittleEndian.AppendUint32(answers, secs)
			answers = append(answers, frac)
		}
	}
	adrAnswer(&sess.ADR, adrStatus)
	if !retry {
		if req := s.adrUplink(&sess.ADR, s.Region, d.ADR, best.dr, best.pk.Freq, best.pk.LSNR); len(req)+len(answers) <= 15 {
			answers = append(answers, req...)
		} else if req != nil {
			sess.ADR.Pending = nil // no room this time
		}
	}

	if !retry {
		up := &Uplink{DevEUI: sess.DevEUI, DevAddr: sess.DevAddr, FCnt: fcnt, Confirmed: d.Confirmed(),
			RSSI: best.pk.RSSI, SNR: best.pk.LSNR, Freq: best.pk.Freq, DR: best.dr, Gateway: best.gw,
			Gateways: len(g.rx), Time: g.when}
		if port > 0 {
			up.FPort, up.Payload = port, plain
		}
		s.Backend.Uplink(ctx, sess, up)
	}

	// Compose the answer for RX1.
	dl := Downlink{ACK: d.Confirmed()}
	if len(answers) <= 15 {
		dl.FOpts = answers
	}
	var queued *Queued
	if !retry {
		queued, _ = s.Backend.NextDownlink(ctx, sess)
	}
	_, rx1DR := s.Region.RX1(best.pk.Freq, best.dr)
	if queued != nil {
		limit := min(s.Region.MaxPayload(rx1DR), s.Region.MaxPayload(s.Region.RX2DR))
		switch {
		case queued.FPort < 1 || queued.FPort > 223:
			s.Backend.DownlinkDone(ctx, sess, queued.ID, errors.New("port must be 1 to 223"))
			queued = nil
		case len(queued.Payload)+len(dl.FOpts) > limit:
			s.Backend.DownlinkDone(ctx, sess, queued.ID, fmt.Errorf("%d bytes is more than this data rate carries (%d)", len(queued.Payload), limit-len(dl.FOpts)))
			queued = nil
		default:
			dl.FPort, dl.Payload, dl.Confirmed = queued.FPort, queued.Payload, queued.Confirmed
		}
	}
	if !dl.ACK && len(dl.FOpts) == 0 && queued == nil && !d.ADRACK {
		if err := s.Backend.Save(ctx, sess); err != nil {
			s.Log.Error("lorawan: could not save counters", "devEUI", sess.DevEUI.String(), "err", err)
		}
		return
	}
	phy, err := buildDownlink(dl, sess.DevAddr, sess.FCntDown, sess.NwkSKey, sess.AppSKey)
	if err != nil {
		return
	}
	sess.FCntDown++
	if err := s.Backend.Save(ctx, sess); err != nil {
		s.Log.Error("lorawan: could not save counters", "devEUI", sess.DevEUI.String(), "err", err)
		return
	}
	s.send(best, phy, rx1Delay, sess, queued)
}

// send schedules phy in the device's receive windows after the uplink r.
func (s *Server) send(r rx, phy []byte, delay time.Duration, sess *Session, q *Queued) {
	job := &txJob{gw: r.gw, session: sess}
	if q != nil {
		job.queued, job.confirm = q.ID, q.Confirmed
	}
	s.mu.Lock()
	link := s.gateways[r.gw]
	s.mu.Unlock()
	if link == nil {
		s.Log.Warn("lorawan: no downlink path to the gateway yet", "gateway", r.gw.String())
		if job.queued != "" {
			s.Backend.DownlinkDone(context.Background(), sess, job.queued, errors.New("the gateway has no downlink path"))
		}
		return
	}
	link.classA(s, r, phy, delay, job)
}

// gwLink is a downlink path to a gateway.
type gwLink interface {
	// classA sends phy in RX1 (RX2 as the fallback) after the uplink r.
	classA(s *Server, r rx, phy []byte, delay time.Duration, job *txJob)
	// classC sends phy now, in RX2.
	classC(s *Server, eui EUI, phy []byte, job *txJob)
}

// udpLink is a Semtech packet forwarder.
type udpLink struct{ addr *net.UDPAddr }

func (l *udpLink) classA(s *Server, r rx, phy []byte, delay time.Duration, job *txJob) {
	freq, dr := s.Region.RX1(r.pk.Freq, r.dr)
	data := base64.StdEncoding.EncodeToString(phy)
	us := uint32(delay / time.Microsecond)
	rx1 := TXPK{Tmst: r.pk.Tmst + us, Freq: freq, RFCh: 0, Powe: s.Region.TxPower, Modu: "LORA",
		Datr: s.Region.Datr(dr), Codr: "4/5", IPol: true, Size: len(phy), NCRC: true, Data: data}
	rx2 := rx1
	rx2.Tmst = r.pk.Tmst + us + uint32(time.Second/time.Microsecond)
	rx2.Freq, rx2.Datr = s.Region.RX2Freq, s.Region.Datr(s.Region.RX2DR)
	job.rx2 = &rx2
	l.transmit(s, rx1, job)
}

func (l *udpLink) classC(s *Server, _ EUI, phy []byte, job *txJob) {
	pk := TXPK{Imme: true, Freq: s.Region.RX2Freq, Powe: s.Region.TxPower, Modu: "LORA",
		Datr: s.Region.Datr(s.Region.RX2DR), Codr: "4/5", IPol: true, Size: len(phy), NCRC: true,
		Data: base64.StdEncoding.EncodeToString(phy)}
	l.transmit(s, pk, job)
}

func (l *udpLink) transmit(s *Server, pk TXPK, job *txJob) {
	body, _ := json.Marshal(map[string]any{"txpk": pk})
	job.silentOK = true // older packet forwarders send no TX_ACK
	token := s.track(job, 3*time.Second)
	s.conn.WriteToUDP(append(gwmpHeader(token, pullResp), body...), l.addr)
}

// track remembers a transmission until the gateway answers or wait passes.
func (s *Server) track(job *txJob, wait time.Duration) uint16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	token := binary.BigEndian.Uint16(random(2))
	for s.tx[token] != nil {
		token++
	}
	s.tx[token] = job
	job.timer = time.AfterFunc(wait, func() {
		if job.silentOK {
			s.txResult(token, "")
		} else {
			s.txResult(token, "no confirmation from the gateway")
		}
	})
	return token
}

// txResult handles a gateway's answer to a transmission (or its absence).
func (s *Server) txResult(token uint16, errText string) {
	s.mu.Lock()
	job, ok := s.tx[token]
	delete(s.tx, token)
	var link gwLink
	if ok {
		link = s.gateways[job.gw]
	}
	s.mu.Unlock()
	if !ok {
		return
	}
	job.timer.Stop()
	ctx := context.Background()
	if errText != "" && errText != "NONE" {
		if ul, isUDP := link.(*udpLink); isUDP && job.rx2 != nil {
			s.Log.Debug("lorawan: RX1 refused by the gateway; trying RX2", "error", errText)
			rx2 := *job.rx2
			ul.transmit(s, rx2, &txJob{gw: job.gw, session: job.session, queued: job.queued, confirm: job.confirm})
			return
		}
		if job.queued != "" {
			s.Backend.DownlinkDone(ctx, job.session, job.queued, fmt.Errorf("the gateway could not send it (%s)", errText))
		}
		return
	}
	if job.queued == "" {
		return
	}
	if job.confirm {
		// a confirmed downlink is settled by the device's next uplink
		s.mu.Lock()
		s.awaitAck[job.session.DevEUI] = job.queued
		s.mu.Unlock()
		return
	}
	s.Backend.DownlinkDone(ctx, job.session, job.queued, nil)
}

// classCLoop sends queued downlinks to Class C devices as they come.
func (s *Server) classCLoop() {
	defer s.wg.Done()
	src, ok := s.Backend.(ClassCSource)
	if !ok {
		return
	}
	t := time.NewTicker(s.ClassCEvery)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		euis, err := src.ClassCPending(context.Background())
		if err != nil {
			s.Log.Warn("lorawan: could not list Class C downlinks", "err", err)
			continue
		}
		for _, eui := range euis {
			s.classC(context.Background(), eui)
		}
	}
}

// classC sends one queued downlink to a Class C device, through the
// gateway that heard it last, if that gateway is connected here.
func (s *Server) classC(ctx context.Context, eui EUI) {
	defer s.lock(eui)()
	sess, err := s.Backend.ByDevEUI(ctx, eui)
	if err != nil || sess == nil || !sess.Active || sess.Class != "C" || sess.LastGateway == (EUI{}) {
		return
	}
	s.mu.Lock()
	link := s.gateways[sess.LastGateway]
	_, waiting := s.awaitAck[eui]
	s.mu.Unlock()
	if link == nil || waiting {
		return // another server has the gateway, or a confirmed downlink is still open
	}
	q, err := s.Backend.NextDownlink(ctx, sess)
	if err != nil || q == nil {
		return
	}
	if limit := s.Region.MaxPayload(s.Region.RX2DR); len(q.Payload) > limit || q.FPort < 1 || q.FPort > 223 {
		s.Backend.DownlinkDone(ctx, sess, q.ID, fmt.Errorf("needs port 1-223 and at most %d bytes at this data rate", limit))
		return
	}
	phy, err := buildDownlink(Downlink{FPort: q.FPort, Payload: q.Payload, Confirmed: q.Confirmed},
		sess.DevAddr, sess.FCntDown, sess.NwkSKey, sess.AppSKey)
	if err != nil {
		return
	}
	sess.FCntDown++
	if err := s.Backend.Save(ctx, sess); err != nil {
		s.Log.Error("lorawan: could not save counters", "devEUI", eui.String(), "err", err)
		s.Backend.DownlinkDone(ctx, sess, q.ID, errors.New("could not save the device's counters"))
		return
	}
	link.classC(s, eui, phy, &txJob{gw: sess.LastGateway, session: sess, queued: q.ID, confirm: q.Confirmed})
}
