package edge

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"

	"github.com/K0I05/signalsmesh/internal/bacnet"
	"github.com/K0I05/signalsmesh/internal/modbus"
)

// Source is one piece of equipment the edge node polls: a PLC, a Modbus
// unit, an OPC UA server, a BACnet device or a roadside device (NTCIP), mapped to
// one SignalsMesh device.
type Source interface {
	Kind() string
	Name() string
	Address() string
	Token() string
	Every() time.Duration
	// Read reads every point once. A point that fails is left out and
	// its error returned; the rest are still reported.
	Read() (map[string]any, []error)
	// Write sets a writable point to a JSON value.
	Write(stream string, value json.RawMessage) error
	Close()
}

// Watcher is a Source that can report changes as they happen instead of
// being polled (OPC UA subscriptions). Watch runs until ctx ends,
// reconnecting as needed.
type Watcher interface {
	Watching() bool
	Watch(ctx context.Context, report func(values map[string]any, errs []error))
}

// Describer is a Source that also says what it is, in attributes that
// change seldom. Describe returns those that may have changed since the
// last time, each a value for JSON.
type Describer interface {
	Describe() (map[string]any, error)
}

// Backlogger is a Source that measures by itself and keeps the results, such
// as a traffic counter. Backlog returns those that came since the state it
// gave the last time, and the state to give the next time; more says that it
// has not given all.
type Backlogger interface {
	Backlog(state json.RawMessage) (readings []Reading, next json.RawMessage, more bool, errs []error)
}

// Eventer is a Source that keeps what has changed, with the time, until
// someone has it, such as an RTU. Events gives it to keep in parts; the
// source forgets a part once keep has returned nil. Now is the time for what
// comes without one.
type Eventer interface {
	Events(now time.Time, keep func([]Reading) error) error
}

// Reading is one from the past.
type Reading struct {
	Time   time.Time
	Values map[string]any
}

// Tender is a Source that has to be looked after between readings: a beacon
// that goes off when its time is up. Tend is called every second and reports
// whether it did anything. Such a source gets its commands on its own, so
// that waiting for one that is slow or gone does not hold up the others.
type Tender interface {
	Tend() (bool, error)
}

// OpenSources makes a Source for every device in the config. Nothing is
// dialled until the first Read.
func OpenSources(cfg *Config) []Source {
	var out []Source
	for i := range cfg.Modbus {
		d := &cfg.Modbus[i]
		out = append(out, &modbusSource{dev: d, client: modbus.NewClient(d.Address)})
	}
	for i := range cfg.PLC {
		out = append(out, newPLCSource(&cfg.PLC[i]))
	}
	for i := range cfg.DNP3 {
		out = append(out, newDNP3Source(&cfg.DNP3[i]))
	}
	for i := range cfg.OPCUA {
		out = append(out, &opcuaSource{dev: &cfg.OPCUA[i]})
	}
	for i := range cfg.BACnet {
		d := &cfg.BACnet[i]
		var route bacnet.Route
		if d.Network > 0 {
			mac, _ := hex.DecodeString(d.MAC)
			route = bacnet.Route{Network: uint16(d.Network), MAC: mac}
		}
		c := bacnet.NewClient(d.Address, route)
		if d.Timeout > 0 {
			c.Timeout = time.Duration(d.Timeout)
		}
		out = append(out, &bacnetSource{dev: d, client: c})
	}
	for i := range cfg.NTCIP {
		out = append(out, newNTCIPSource(&cfg.NTCIP[i]))
	}
	for i := range cfg.Sensors {
		out = append(out, &sensorSource{dev: &cfg.Sensors[i]})
	}
	for i := range cfg.Beacons {
		out = append(out, newBeaconSource(cfg, &cfg.Beacons[i]))
	}
	return out
}

// ---- Modbus ----

type modbusSource struct {
	dev    *ModbusDevice
	client *modbus.Client
}

func (s *modbusSource) Kind() string    { return "modbus" }
func (s *modbusSource) Name() string    { return s.dev.Name }
func (s *modbusSource) Address() string { return s.dev.Address }
func (s *modbusSource) Token() string   { return s.dev.Token }
func (s *modbusSource) totals() map[string]*Total {
	return totalsOf(s.dev.Points, func(p *ModbusPoint) (string, *Total) { return p.Stream, p.Total })
}
func (s *modbusSource) Every() time.Duration            { return s.dev.Every.or(10 * time.Second) }
func (s *modbusSource) Read() (map[string]any, []error) { return Read(s.client, s.dev) }
func (s *modbusSource) Close()                          { s.client.Close() }

func (s *modbusSource) Write(stream string, value json.RawMessage) error {
	var pt *ModbusPoint
	for i := range s.dev.Points {
		if s.dev.Points[i].Stream == stream {
			pt = &s.dev.Points[i]
		}
	}
	if pt == nil || !pt.Writable {
		return fmt.Errorf("%q is not a writable point on %s", stream, s.dev.Name)
	}
	unit := byte(s.dev.Unit)
	if pt.Table == "coil" {
		var on bool
		if err := json.Unmarshal(value, &on); err != nil {
			return errors.New("a coil takes true or false")
		}
		return s.client.WriteCoil(unit, uint16(pt.Address), on)
	}
	var v float64
	if err := json.Unmarshal(value, &v); err != nil {
		return errors.New("a register takes a number")
	}
	if err := pt.Limits.allow(v); err != nil {
		return err
	}
	regs, err := modbus.Encode(pt.Type, (v-pt.Offset)/pt.Scale, pt.WordSwap)
	if err != nil {
		return err
	}
	return s.client.WriteRegisters(unit, uint16(pt.Address), regs)
}

// ---- BACnet ----

type bacnetSource struct {
	dev    *BACnetDevice
	client *bacnet.Client
}

func (s *bacnetSource) Kind() string    { return "bacnet" }
func (s *bacnetSource) Name() string    { return s.dev.Name }
func (s *bacnetSource) Address() string { return bacnet.WithPort(s.dev.Address) }
func (s *bacnetSource) Token() string   { return s.dev.Token }
func (s *bacnetSource) totals() map[string]*Total {
	return totalsOf(s.dev.Points, func(p *BACnetPoint) (string, *Total) { return p.Stream, p.Total })
}
func (s *bacnetSource) Every() time.Duration { return s.dev.Every.or(30 * time.Second) }
func (s *bacnetSource) Close()               { s.client.Close() }

func (s *bacnetSource) Read() (map[string]any, []error) {
	values := map[string]any{}
	var errs []error
	refs := make([]bacnet.PropRef, len(s.dev.Points))
	for i := range s.dev.Points {
		refs[i] = bacnet.PropRef{Object: s.dev.Points[i].object, Property: s.dev.Points[i].property}
	}
	// ReadPropertyMultiple where the device has it (one request for many
	// points), one ReadProperty per point where it doesn't.
	results, err := s.client.ReadMultiple(refs)
	if err != nil && !bacnet.IsUnknown(err) && !isRefusal(err) {
		return values, []error{fmt.Errorf("%s: %w", s.dev.Name, err)}
	}
	for i, r := range results {
		p := &s.dev.Points[i]
		if r.Err != nil {
			errs = append(errs, fmt.Errorf("%s (%s): %w", p.Stream, p.Object, r.Err))
			continue
		}
		if r.Value == nil {
			continue // NULL: nothing to report
		}
		p.put(values, p.Stream, r.Value, p.Scale, p.Offset)
	}
	return values, errs
}

func isRefusal(err error) bool {
	var e *bacnet.Error
	return errors.As(err, &e)
}

func (s *bacnetSource) Write(stream string, value json.RawMessage) error {
	var pt *BACnetPoint
	for i := range s.dev.Points {
		if s.dev.Points[i].Stream == stream {
			pt = &s.dev.Points[i]
		}
	}
	if pt == nil || !pt.Writable {
		return fmt.Errorf("%q is not a writable point on %s", stream, s.dev.Name)
	}
	var v any
	if err := json.Unmarshal(value, &v); err != nil {
		return errors.New("value must be JSON")
	}
	switch x := v.(type) {
	case float64:
		if err := pt.Limits.allow(x); err != nil {
			return err
		}
		v = (x - pt.Offset) / pt.Scale
	case bool, nil: // nil relinquishes the priority slot
	default:
		return errors.New("a BACnet point takes a number, true/false or null")
	}
	return s.client.WriteProperty(pt.object, pt.property, v, pt.Priority)
}

// ---- OPC UA ----

type opcuaSource struct {
	dev *OPCUADevice

	mu     sync.Mutex
	client *opcua.Client
	types  map[string]ua.TypeID // variant type of each writable node, learned on read
}

func (s *opcuaSource) Kind() string    { return "opcua" }
func (s *opcuaSource) Name() string    { return s.dev.Name }
func (s *opcuaSource) Address() string { return s.dev.Endpoint }
func (s *opcuaSource) Token() string   { return s.dev.Token }
func (s *opcuaSource) totals() map[string]*Total {
	return totalsOf(s.dev.Points, func(p *OPCUAPoint) (string, *Total) { return p.Stream, p.Total })
}
func (s *opcuaSource) Every() time.Duration { return s.dev.Every.or(10 * time.Second) }

func (s *opcuaSource) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop()
}

func (s *opcuaSource) drop() {
	if s.client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		s.client.Close(ctx)
		cancel()
		s.client = nil
	}
}

var securityModes = map[string]ua.MessageSecurityMode{
	"none": ua.MessageSecurityModeNone, "sign": ua.MessageSecurityModeSign,
	"encrypt": ua.MessageSecurityModeSignAndEncrypt,
}

// connect opens a session, picking the server's endpoint that matches the
// configured security.
func (s *opcuaSource) connect(ctx context.Context) error {
	if s.client != nil {
		return nil
	}
	d := s.dev
	mode := securityModes[d.Security]
	auth := ua.UserTokenTypeAnonymous
	if d.Username != "" {
		auth = ua.UserTokenTypeUserName
	}
	opts := []opcua.Option{opcua.RequestTimeout(10 * time.Second), opcua.DialTimeout(5 * time.Second),
		opcua.AutoReconnect(false), opcua.ApplicationURI("urn:signalsmesh:smedge"),
		opcua.SessionName("smedge")}
	if d.CertFile != "" {
		opts = append(opts, opcua.CertificateFile(d.CertFile), opcua.PrivateKeyFile(d.KeyFile))
	}
	eps, err := opcua.GetEndpoints(ctx, d.Endpoint)
	if err != nil {
		return err
	}
	policy := ""
	if mode != ua.MessageSecurityModeNone {
		policy = "http://opcfoundation.org/UA/SecurityPolicy#" + d.Policy
	} else {
		policy = ua.SecurityPolicyURINone
	}
	var ep *ua.EndpointDescription
	for _, e := range eps {
		if e.SecurityPolicyURI == policy && e.SecurityMode == mode {
			ep = e
			break
		}
	}
	if ep == nil {
		return fmt.Errorf("the server offers no %s endpoint with policy %s", d.Security, d.Policy)
	}
	// Dial the configured address even if the server advertises another
	// host name (common behind NAT or in containers).
	ep.EndpointURL = d.Endpoint
	opts = append(opts, opcua.SecurityFromEndpoint(ep, auth))
	if d.Username != "" {
		opts = append(opts, opcua.AuthUsername(d.Username, d.Password))
	} else {
		opts = append(opts, opcua.AuthAnonymous())
	}
	c, err := opcua.NewClient(d.Endpoint, opts...)
	if err != nil {
		return err
	}
	if err := c.Connect(ctx); err != nil {
		c.Close(ctx)
		return err
	}
	s.client = c
	return nil
}

func (s *opcuaSource) Read() (map[string]any, []error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.connect(ctx); err != nil {
		return nil, []error{fmt.Errorf("connect %s: %w", s.dev.Endpoint, err)}
	}
	req := &ua.ReadRequest{TimestampsToReturn: ua.TimestampsToReturnNeither}
	for i := range s.dev.Points {
		req.NodesToRead = append(req.NodesToRead, &ua.ReadValueID{NodeID: s.dev.Points[i].node,
			AttributeID: ua.AttributeIDValue})
	}
	res, err := s.client.Read(ctx, req)
	if err != nil {
		s.drop() // reconnect next round
		return nil, []error{fmt.Errorf("read %s: %w", s.dev.Endpoint, err)}
	}
	values := map[string]any{}
	var errs []error
	if s.types == nil {
		s.types = map[string]ua.TypeID{}
	}
	for i, r := range res.Results {
		if i >= len(s.dev.Points) {
			break
		}
		p := &s.dev.Points[i]
		if r.Status != ua.StatusOK {
			errs = append(errs, fmt.Errorf("%s (%s): %v", p.Stream, p.Node, r.Status))
			continue
		}
		if r.Value == nil {
			continue
		}
		s.types[p.Stream] = r.Value.Type()
		v, err := plain(r.Value.Value())
		if err != nil {
			errs = append(errs, fmt.Errorf("%s (%s): %w", p.Stream, p.Node, err))
			continue
		}
		p.put(values, p.Stream, v, p.Scale, p.Offset)
	}
	return values, errs
}

func (s *opcuaSource) Watching() bool { return s.dev.Subscribe }

// Watch keeps a subscription open and reports each batch of changes.
func (s *opcuaSource) Watch(ctx context.Context, report func(map[string]any, []error)) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := s.watchOnce(ctx, report, func() { backoff = time.Second })
		if ctx.Err() != nil {
			return
		}
		report(nil, []error{fmt.Errorf("subscription to %s: %w", s.dev.Endpoint, err)})
		s.mu.Lock()
		s.drop()
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (s *opcuaSource) watchOnce(ctx context.Context, report func(map[string]any, []error), ok func()) error {
	s.mu.Lock()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	err := s.connect(cctx)
	cancel()
	client := s.client
	if s.types == nil {
		s.types = map[string]ua.TypeID{}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	interval := s.dev.PublishInterval.or(time.Second)
	ch := make(chan *opcua.PublishNotificationData, 64)
	sub, err := client.Subscribe(ctx, &opcua.SubscriptionParameters{Interval: interval}, ch)
	if err != nil {
		return err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		sub.Cancel(cctx)
		cancel()
	}()
	points := s.dev.Points
	var items []*ua.MonitoredItemCreateRequest
	for i := range points {
		req := opcua.NewMonitoredItemCreateRequestWithDefaults(points[i].node, ua.AttributeIDValue, uint32(i))
		req.RequestedParameters.SamplingInterval = float64(interval.Milliseconds())
		if d := points[i].Deadband; d > 0 {
			req.RequestedParameters.Filter = ua.NewExtensionObject(&ua.DataChangeFilter{
				Trigger: ua.DataChangeTriggerStatusValue, DeadbandType: 1, // absolute
				DeadbandValue: d / math.Abs(points[i].Scale)})
		}
		items = append(items, req)
	}
	res, err := sub.Monitor(ctx, ua.TimestampsToReturnNeither, items...)
	if err != nil {
		return err
	}
	var errs []error
	for i, r := range res.Results {
		if i < len(points) && r.StatusCode != ua.StatusOK {
			errs = append(errs, fmt.Errorf("%s (%s): %v", points[i].Stream, points[i].Node, r.StatusCode))
		}
	}
	if len(errs) == len(points) {
		return errors.Join(errs...)
	}
	if len(errs) > 0 {
		report(nil, errs)
	}
	ok()
	last := map[string]float64{} // last reported value, for deadbands
	check := time.NewTicker(15 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-check.C:
			if client.State() != opcua.Connected {
				return errors.New("connection lost")
			}
		case n := <-ch:
			if n.Error != nil {
				return n.Error
			}
			switch v := n.Value.(type) {
			case *ua.StatusChangeNotification:
				if v.Status != ua.StatusOK {
					return fmt.Errorf("subscription ended: %v", v.Status)
				}
			case *ua.DataChangeNotification:
				values := map[string]any{}
				var errs []error
				for _, item := range v.MonitoredItems {
					h := int(item.ClientHandle)
					if h >= len(points) || item.Value == nil {
						continue
					}
					p := &points[h]
					dv := item.Value
					if dv.Status != ua.StatusOK {
						errs = append(errs, fmt.Errorf("%s (%s): %v", p.Stream, p.Node, dv.Status))
						continue
					}
					if dv.Value == nil {
						continue
					}
					s.mu.Lock()
					s.types[p.Stream] = dv.Value.Type()
					s.mu.Unlock()
					val, err := plain(dv.Value.Value())
					if err != nil {
						errs = append(errs, fmt.Errorf("%s (%s): %w", p.Stream, p.Node, err))
						continue
					}
					got := map[string]any{}
					p.put(got, p.Stream, val, p.Scale, p.Offset)
					if fault, ok := got[faultStream(p.Stream)]; ok {
						values[faultStream(p.Stream)] = fault
					}
					if val = got[p.Stream]; val == nil {
						continue // a fault of the signal
					}
					if f, isNum := val.(float64); isNum && p.Deadband > 0 {
						if prev, seen := last[p.Stream]; seen && math.Abs(f-prev) < p.Deadband {
							continue // the server may not apply deadbands itself
						}
						last[p.Stream] = f
					}
					values[p.Stream] = val
				}
				if len(values) > 0 || len(errs) > 0 {
					report(values, errs)
				}
			}
		}
	}
}

// plain turns an OPC UA value into what a stream holds.
func plain(v any) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, errors.New("empty value")
	case bool, string:
		return x, nil
	case float32:
		return float64(x), nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, errors.New("not a finite number")
		}
		return x, nil
	case int8:
		return float64(x), nil
	case int16:
		return float64(x), nil
	case int32:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case uint8:
		return float64(x), nil
	case uint16:
		return float64(x), nil
	case uint32:
		return float64(x), nil
	case uint64:
		return float64(x), nil
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano), nil
	case *ua.LocalizedText:
		return x.Text, nil
	}
	return nil, fmt.Errorf("values of type %T are not supported", v)
}

// typed converts a number or bool to the node's own variant type, which
// servers require on write.
func typed(v any, t ua.TypeID) (any, error) {
	if b, ok := v.(bool); ok {
		if t != ua.TypeIDBoolean && t != 0 {
			return nil, errors.New("this node does not take true/false")
		}
		return b, nil
	}
	f, ok := v.(float64)
	if !ok {
		if s, ok := v.(string); ok && (t == ua.TypeIDString || t == 0) {
			return s, nil
		}
		return nil, errors.New("value must be a number, true/false or text")
	}
	whole := f == math.Trunc(f)
	in := func(lo, hi float64) bool { return whole && f >= lo && f <= hi }
	switch t {
	case ua.TypeIDFloat:
		return float32(f), nil
	case ua.TypeIDDouble, 0:
		return f, nil
	case ua.TypeIDSByte:
		if in(math.MinInt8, math.MaxInt8) {
			return int8(f), nil
		}
	case ua.TypeIDByte:
		if in(0, math.MaxUint8) {
			return uint8(f), nil
		}
	case ua.TypeIDInt16:
		if in(math.MinInt16, math.MaxInt16) {
			return int16(f), nil
		}
	case ua.TypeIDUint16:
		if in(0, math.MaxUint16) {
			return uint16(f), nil
		}
	case ua.TypeIDInt32:
		if in(math.MinInt32, math.MaxInt32) {
			return int32(f), nil
		}
	case ua.TypeIDUint32:
		if in(0, math.MaxUint32) {
			return uint32(f), nil
		}
	case ua.TypeIDInt64:
		if in(-1<<53, 1<<53) {
			return int64(f), nil
		}
	case ua.TypeIDUint64:
		if in(0, 1<<53) {
			return uint64(f), nil
		}
	case ua.TypeIDBoolean:
		return nil, errors.New("this node takes true/false")
	default:
		return nil, fmt.Errorf("writing %v nodes is not supported", t)
	}
	return nil, fmt.Errorf("%v does not fit this node's type (%v)", f, t)
}

func (s *opcuaSource) Write(stream string, value json.RawMessage) error {
	var pt *OPCUAPoint
	for i := range s.dev.Points {
		if s.dev.Points[i].Stream == stream {
			pt = &s.dev.Points[i]
		}
	}
	if pt == nil || !pt.Writable {
		return fmt.Errorf("%q is not a writable point on %s", stream, s.dev.Name)
	}
	var v any
	if err := json.Unmarshal(value, &v); err != nil {
		return errors.New("value must be JSON")
	}
	if f, ok := v.(float64); ok {
		if err := pt.Limits.allow(f); err != nil {
			return err
		}
		v = (f - pt.Offset) / pt.Scale
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.connect(ctx); err != nil {
		return err
	}
	t, known := s.types[stream]
	if !known { // not read yet: ask the server what it holds
		res, err := s.client.Read(ctx, &ua.ReadRequest{NodesToRead: []*ua.ReadValueID{{NodeID: pt.node,
			AttributeID: ua.AttributeIDValue}}})
		if err != nil {
			s.drop()
			return err
		}
		if len(res.Results) == 1 && res.Results[0].Value != nil {
			t = res.Results[0].Value.Type()
		}
	}
	tv, err := typed(v, t)
	if err != nil {
		return err
	}
	variant, err := ua.NewVariant(tv)
	if err != nil {
		return err
	}
	res, err := s.client.Write(ctx, &ua.WriteRequest{NodesToWrite: []*ua.WriteValue{{NodeID: pt.node,
		AttributeID: ua.AttributeIDValue, Value: &ua.DataValue{EncodingMask: ua.DataValueValue, Value: variant}}}})
	if err != nil {
		s.drop()
		return err
	}
	if len(res.Results) == 1 && res.Results[0] != ua.StatusOK {
		return fmt.Errorf("the server refused the write: %v", res.Results[0])
	}
	return nil
}
