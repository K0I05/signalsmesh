// Package ntcip reads roadside traffic equipment over NTCIP, the North
// American standards for ITS field devices: dynamic message signs (NTCIP
// 1203), environmental sensor stations (1204), transportation sensor
// systems, that is vehicle detectors (1209), lighting (1213), roadside units
// (1218), and traffic signal controllers (1202, and 1211 for signal
// priority) with their field masters (1210). All of them are SNMP agents
// with standard objects. Server stands in for a device in tests and in
// smedge's simulator.
package ntcip

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gosnmp/gosnmp"
)

// DefaultPort is where agents listen unless told otherwise.
const DefaultPort = 161

// The standards' object trees, under nema.transportation.devices.
const (
	devices = "1.3.6.1.4.1.1206.4.2"
	dms     = devices + ".3"
	tss     = devices + ".4"
	ess     = devices + ".5"
	asc     = devices + ".1"
	global  = devices + ".6"
	ssm     = devices + ".10"
	scp     = devices + ".11"
)

// Options says how to reach a device.
type Options struct {
	Address string // host or host:port
	// Version is 1 (what most NTCIP devices speak, and the default), 2c or 3.
	Version string
	// Community and WriteCommunity are for versions 1 and 2c. Community
	// defaults to public, WriteCommunity to Community.
	Community, WriteCommunity string
	// Username and the rest are for version 3. Without AuthPassword
	// messages are not signed; without PrivPassword not encrypted.
	Username                   string
	AuthProtocol, AuthPassword string // MD5, SHA (default), SHA256 or SHA512
	PrivProtocol, PrivPassword string // DES, AES (default) or AES256
	Timeout                    time.Duration
}

var authProtocols = map[string]gosnmp.SnmpV3AuthProtocol{"": gosnmp.SHA, "MD5": gosnmp.MD5, "SHA": gosnmp.SHA,
	"SHA256": gosnmp.SHA256, "SHA512": gosnmp.SHA512}

var privProtocols = map[string]gosnmp.SnmpV3PrivProtocol{"": gosnmp.AES, "DES": gosnmp.DES, "AES": gosnmp.AES,
	"AES256": gosnmp.AES256}

// Check reports what is wrong with the options, if anything.
func (o Options) Check() error {
	_, err := o.session()
	return err
}

// WithPort adds the default port to an address without one.
func WithPort(address string) string {
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address
	}
	return net.JoinHostPort(strings.Trim(address, "[]"), strconv.Itoa(DefaultPort))
}

func (o Options) session() (*gosnmp.GoSNMP, error) {
	host, port, err := net.SplitHostPort(WithPort(o.Address))
	if err != nil || host == "" {
		return nil, errors.New("address must be a host or host:port")
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return nil, errors.New("the address has a bad port")
	}
	g := &gosnmp.GoSNMP{Target: host, Port: uint16(p), Timeout: o.Timeout, Retries: 1, MaxOids: gosnmp.MaxOids}
	if g.Timeout <= 0 {
		g.Timeout = 3 * time.Second
	}
	switch o.Version {
	case "", "1":
		g.Version = gosnmp.Version1
	case "2c":
		g.Version = gosnmp.Version2c
	case "3":
		g.Version = gosnmp.Version3
	default:
		return nil, errors.New("version must be 1, 2c or 3")
	}
	if g.Version != gosnmp.Version3 {
		if o.Username != "" || o.AuthPassword != "" || o.PrivPassword != "" {
			return nil, errors.New("username and passwords are for version 3")
		}
		g.Community = o.Community
		if g.Community == "" {
			g.Community = "public"
		}
		return g, nil
	}
	if o.Community != "" || o.WriteCommunity != "" {
		return nil, errors.New("version 3 uses a username, not a community")
	}
	if o.Username == "" {
		return nil, errors.New("version 3 needs a username")
	}
	auth, ok := authProtocols[strings.ToUpper(o.AuthProtocol)]
	if !ok {
		return nil, errors.New("authProtocol must be MD5, SHA, SHA256 or SHA512")
	}
	priv, ok := privProtocols[strings.ToUpper(o.PrivProtocol)]
	if !ok {
		return nil, errors.New("privProtocol must be DES, AES or AES256")
	}
	usm := &gosnmp.UsmSecurityParameters{UserName: o.Username,
		AuthenticationProtocol: gosnmp.NoAuth, PrivacyProtocol: gosnmp.NoPriv}
	g.MsgFlags = gosnmp.NoAuthNoPriv
	if o.AuthPassword != "" {
		if len(o.AuthPassword) < 8 {
			return nil, errors.New("authPassword needs at least 8 characters")
		}
		usm.AuthenticationProtocol, usm.AuthenticationPassphrase = auth, o.AuthPassword
		g.MsgFlags = gosnmp.AuthNoPriv
	}
	if o.PrivPassword != "" {
		if o.AuthPassword == "" {
			return nil, errors.New("privPassword needs authPassword too")
		}
		if len(o.PrivPassword) < 8 {
			return nil, errors.New("privPassword needs at least 8 characters")
		}
		usm.PrivacyProtocol, usm.PrivacyPassphrase = priv, o.PrivPassword
		g.MsgFlags = gosnmp.AuthPriv
	}
	g.SecurityModel, g.SecurityParameters = gosnmp.UserSecurityModel, usm
	return g, nil
}

// Client talks to one device. It is safe for concurrent use; requests go
// out one at a time, as small controllers expect.
type Client struct {
	opts Options

	mu   sync.Mutex
	snmp *gosnmp.GoSNMP
	// missing holds objects the device said it does not have, and when to
	// ask again, so optional ones don't cost a round trip on every poll.
	missing map[string]time.Time

	zones   []int // detector zones found on the device
	zonesAt time.Time
	seen    map[int]string // last sample reported per zone

	outputZones map[int]int64 // the zone behind each output
	outputsAt   time.Time

	urgent    atomic.Int32              // messages waiting to be shown; reading pictures makes way
	filesAt   time.Time                 // when a sign's fonts and graphics were last listed
	lists     map[*fileTable][]SignFile // what was found then
	described bool                      // SignAttributes gave all of it
	pictures  map[string]SignFile       // those it gave

	stationAt time.Time // when a weather station was last described

	detector detectorState

	lights *lighting // of a lighting controller
	unit   *roadside // of a roadside unit

	signal signalMemory
	master masterMemory
	now    func() time.Time // for signals; tests change it
}

// recheck is how long an object the device lacks is left alone.
const recheck = time.Hour

// getSize is how many objects are asked for at once.
const getSize = 16

// NewClient makes a client. Nothing is sent until the first request.
func NewClient(o Options) *Client {
	return &Client{opts: o, missing: map[string]time.Time{}, seen: map[int]string{},
		outputZones: map[int]int64{}, now: time.Now}
}

// Close drops the connection; the next request opens a new one.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop()
}

func (c *Client) drop() {
	if c.snmp != nil {
		c.snmp.Close()
		c.snmp = nil
	}
}

func (c *Client) connect() error {
	if c.snmp != nil {
		return nil
	}
	g, err := c.opts.session()
	if err != nil {
		return err
	}
	if err := g.Connect(); err != nil {
		g.Close()
		return err
	}
	c.snmp = g
	return nil
}

// values holds answers by OID: int64 for numbers, []byte for strings.
type values map[string]any

func (v values) num(oid string) (int64, bool) {
	n, ok := v[oid].(int64)
	return n, ok
}

func (v values) bytes(oid string) ([]byte, bool) {
	b, ok := v[oid].([]byte)
	return b, ok
}

// get asks for objects. Those the device doesn't have are left out.
func (c *Client) get(oids ...string) (values, error) {
	if err := c.connect(); err != nil {
		return nil, err
	}
	out := values{}
	now := time.Now()
	var ask []string
	for _, o := range oids {
		if now.After(c.missing[o]) {
			ask = append(ask, o)
		}
	}
	for len(ask) > 0 {
		n := min(getSize, len(ask))
		if err := c.fetch(ask[:n], out); err != nil {
			c.drop()
			return nil, err
		}
		ask = ask[n:]
	}
	return out, nil
}

// fetch gets objects in one request. SNMP version 1 refuses the whole
// request when one object is missing and says which, so that one is taken
// out and the rest asked for again.
func (c *Client) fetch(oids []string, out values) error {
	for len(oids) > 0 {
		res, err := c.snmp.Get(oids)
		if err != nil {
			return err
		}
		if res.Error == gosnmp.NoError {
			for i, v := range res.Variables {
				if i >= len(oids) {
					break
				}
				if x, ok := plain(v); ok {
					out[oids[i]] = x
				} else {
					c.missing[oids[i]] = time.Now().Add(recheck)
				}
			}
			return nil
		}
		i := int(res.ErrorIndex) - 1
		if len(oids) == 1 {
			i = 0
		}
		if res.Error == gosnmp.TooBig || i < 0 || i >= len(oids) {
			if len(oids) == 1 {
				return nil
			}
			half := len(oids) / 2
			if err := c.fetch(oids[:half], out); err != nil {
				return err
			}
			oids = oids[half:]
			continue
		}
		if res.Error == gosnmp.NoSuchName {
			c.missing[oids[i]] = time.Now().Add(recheck)
		}
		oids = append(append([]string{}, oids[:i]...), oids[i+1:]...)
	}
	return nil
}

// plain turns an answer into int64 or []byte; ok is false for an object
// the device doesn't have.
func plain(v gosnmp.SnmpPDU) (any, bool) {
	switch x := v.Value.(type) {
	case []byte:
		return x, true
	case string:
		return []byte(x), true
	case nil:
		return nil, false
	}
	switch v.Type {
	case gosnmp.Integer, gosnmp.Counter32, gosnmp.Gauge32, gosnmp.TimeTicks, gosnmp.Uinteger32, gosnmp.Counter64:
		return gosnmp.ToBigInt(v.Value).Int64(), true
	}
	return nil, false
}

// column reads a table column: its values by the rest of the OID.
func (c *Client) column(oid string) (values, error) {
	if err := c.connect(); err != nil {
		return nil, err
	}
	pdus, err := c.snmp.WalkAll(oid)
	if err != nil {
		c.drop()
		return nil, err
	}
	out := values{}
	for _, p := range pdus {
		index, ok := strings.CutPrefix(strings.TrimPrefix(p.Name, "."), oid+".")
		if x, has := plain(p); ok && has {
			out[index] = x
		}
	}
	return out, nil
}

// setError is a refusal to set an object, as opposed to no answer.
type setError struct{ code gosnmp.SNMPError }

func (e *setError) Error() string {
	switch e.code {
	case gosnmp.NoSuchName, gosnmp.NoAccess, gosnmp.NotWritable, gosnmp.AuthorizationError, gosnmp.ReadOnly:
		return fmt.Sprintf("the device does not allow it (%s); check the write community or user", e.code)
	}
	return fmt.Sprintf("the device refused it (%s)", e.code)
}

// full tells whether it is the answer of a priority request server without
// room, which NTCIP 1211 has say noSuchName.
func (e *setError) full() bool { return e.code == gosnmp.NoSuchName || e.code == gosnmp.NotWritable }

func refused(err error) bool {
	var e *setError
	return errors.As(err, &e)
}

// object is a value to write: an int or []byte.
type object struct {
	oid   string
	value any
}

func (c *Client) set(oid string, v any) error { return c.setAll(object{oid, v}) }

// setAll writes objects in one request. The device takes all or none.
func (c *Client) setAll(objects ...object) error {
	if err := c.connect(); err != nil {
		return err
	}
	var pdus []gosnmp.SnmpPDU
	for _, o := range objects {
		pdu := gosnmp.SnmpPDU{Name: o.oid, Value: o.value, Type: gosnmp.Integer}
		if _, ok := o.value.([]byte); ok {
			pdu.Type = gosnmp.OctetString
		}
		pdus = append(pdus, pdu)
	}
	if c.opts.WriteCommunity != "" {
		read := c.snmp.Community
		c.snmp.Community = c.opts.WriteCommunity
		defer func(g *gosnmp.GoSNMP) { g.Community = read }(c.snmp)
	}
	res, err := c.snmp.Set(pdus)
	if err != nil {
		c.drop()
		if c.opts.Version != "3" {
			// Agents stay silent when the community is wrong.
			return fmt.Errorf("no answer to a write; is the write community right? (%w)", err)
		}
		return err
	}
	if res.Error != gosnmp.NoError {
		return &setError{res.Error}
	}
	return nil
}
