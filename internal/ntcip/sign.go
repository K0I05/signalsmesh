package ntcip

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// NTCIP 1203 objects.
const (
	maxChangeable = dms + ".5.3.0"
	msgRow        = dms + ".5.8.1" // dmsMessageEntry: memory type, number
	msgMulti      = msgRow + ".3"
	msgOwner      = msgRow + ".4"
	msgCRC        = msgRow + ".5"
	msgBeacon     = msgRow + ".6"
	msgPixel      = msgRow + ".7"
	msgPriority   = msgRow + ".8"
	msgStatus     = msgRow + ".9"
	validateError = dms + ".5.9.0"

	controlMode   = dms + ".6.1.0"
	activate      = dms + ".6.3.0"
	timeLeft      = dms + ".6.4.0"
	tableSource   = dms + ".6.5.0"
	sourceMode    = dms + ".6.7.0"
	activateError = dms + ".6.17.0"
	multiError    = dms + ".6.18.0"
	multiErrorPos = dms + ".6.19.0"
	activateState = dms + ".6.25.0"
	activateV4    = dms + ".6.26.0"

	doorOpen   = dms + ".9.6.0"
	shortError = dms + ".9.7.1.0"
)

// Message memory types and row states.
const (
	memChangeable = 3
	memCurrent    = 5
	memBlank      = 7

	modeLocal = 2 // dmsControlMode

	rowNotUsed     = 1
	rowModifying   = 2
	rowValidating  = 3
	rowValid       = 4
	rowError       = 5
	rowModifyReq   = 6
	rowValidateReq = 7
	rowNotUsedReq  = 8
)

// forever is the duration of a message that stays until replaced.
const forever = 65535

// owner marks messages this program stored on a sign.
const owner = "SignalsMesh"

var (
	controlModes = names("other", "local", "external", "central", "central_override", "simulation")
	sourceModes  = names("other", "local", "external", "port", "port", "port", "port", "central", "schedule",
		"power_recovery", "reset", "comm_loss", "power_loss", "end_of_duration")
	signErrors = []string{"other", "communications", "power", "attached_device", "lamp", "pixel", "photocell",
		"message", "controller", "temperature_warning", "climate_control", "critical_temperature", "drum_rotor",
		"door_open", "humidity", "invisible_text"}

	activateErrors = names("an error the sign does not explain", "no error",
		"a message with a higher priority is showing", "the message is not valid", "the sign lacks that message memory",
		"the sign lacks that message number", "the message checksum does not match", "the message markup has an error",
		"the sign is under local control", "the sign is under central control", "another center has overridden control",
		"the default font is missing", "the beacon plan is missing")
	validateErrors = names("an error the sign does not explain", "no error", "the sign has no such beacons",
		"the sign has no pixel service", "the message markup has an error")
	multiErrors = names("an error the sign does not explain", "no error", "unsupported tag", "unsupported tag value",
		"the text does not fit the sign", "font not defined", "a character is not in the font",
		"a field device is missing", "a field device has a fault", "that part can't flash", "tags conflict",
		"too many pages", "wrong font version", "wrong graphic version", "graphic not defined",
		"bad character encoding")
)

// currentMulti is the message that the sign shows.
var currentMulti = fmt.Sprintf("%s.%d.1", msgMulti, memCurrent)

// ErrOutranked is why a sign refuses a message while it shows one with a
// higher priority.
var ErrOutranked = errors.New("could not show the message: a message with a higher priority is showing")

// showing is the markup of the message on the sign, from currentMulti and
// tableSource; empty when the sign is blank.
func (v values) showing() (string, bool) {
	b, ok := v.bytes(currentMulti)
	if id, known := v.bytes(tableSource); known && len(id) > 0 && id[0] == memBlank {
		b = nil
	}
	return decodeText(b), ok
}

// ReadSign reads what a sign is showing and how it is: message (the text;
// empty when blank), message_multi (with its markup), minutes_left (0 when
// it has no end), control_mode, message_source, error with the kinds in
// errors, and what readFaults adds. Every hour and after a change it also
// lists the fonts and graphics on the sign.
func (c *Client) ReadSign() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, err := c.get(currentMulti, controlMode, sourceMode, timeLeft, tableSource, shortError, doorOpen)
	if err != nil {
		return nil, []error{err}
	}
	if len(v) == 0 {
		clear(c.missing)
		return nil, []error{errors.New("the device answers but is not a message sign (NTCIP 1203)")}
	}
	out := map[string]any{}
	if multi, ok := v.showing(); ok {
		out["message_multi"], out["message"] = multi, PlainText(multi)
	}
	if n, ok := v.num(controlMode); ok {
		out["control_mode"] = controlModes(n)
	}
	if n, ok := v.num(sourceMode); ok {
		out["message_source"] = sourceModes(n)
	}
	if n, ok := v.num(timeLeft); ok {
		if n == forever {
			n = 0
		}
		out["minutes_left"] = float64(n)
	}
	if n, ok := v.num(shortError); ok {
		var active []string
		for i, name := range signErrors {
			if n&(1<<i) != 0 {
				active = append(active, name)
			}
		}
		out["error"], out["errors"] = len(active) > 0, strings.Join(active, ", ")
	}
	if n, ok := v.num(doorOpen); ok {
		out["door_open"] = n != 0
	}
	if err := c.readFaults(out); err != nil {
		return out, []error{fmt.Errorf("could not read what is wrong with the sign: %w", err)}
	}
	if time.Since(c.filesAt) > recheck {
		lists := map[*fileTable][]SignFile{}
		for _, t := range []*fileTable{&fontTable, &graphicTable} {
			files, err := c.files(t)
			if err != nil {
				return out, []error{fmt.Errorf("could not list the %ss on the sign: %w", t.what, err)}
			}
			lists[t] = files
			var list []string
			for _, f := range files {
				if f.used() {
					list = append(list, f.String())
				}
			}
			if len(files) > 0 {
				out[t.what+"s"] = strings.Join(list, "\n")
			}
		}
		c.filesAt, c.lists, c.described = time.Now(), lists, false
	}
	return out, nil
}

// Message is what to show on a sign.
type Message struct {
	// Text is plain text; a line break starts a new line, an empty line a
	// new page. Multi is the message in MULTI markup instead. With neither
	// the sign goes blank.
	Text  string `json:"text"`
	Multi string `json:"multi"`
	// Minutes is how long it stays (default 60). 0 keeps it until replaced.
	Minutes *int `json:"minutes"`
	// Priority, 1 to 255 (default 128): the message replaces one of the same
	// or a lower priority, and stays when something lower comes along.
	Priority int  `json:"priority"`
	Beacon   bool `json:"beacon"` // flash the sign's beacons
	// Replaces is the text or markup of a message. If the sign shows anything
	// else by now, it is left as it is, which is no error.
	Replaces string `json:"replaces"`
}

// ParseMessage reads a Message from JSON. A plain string is its text, null
// blanks the sign.
func ParseMessage(b []byte) (Message, error) {
	var m Message
	if len(b) > 0 && bytes.TrimSpace(b)[0] == '"' {
		if err := json.Unmarshal(b, &m.Text); err != nil {
			return m, errors.New("the message must be text or an object")
		}
	} else {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			return m, errors.New(`a message is text, null, or like {"text": "ICE AHEAD", "minutes": 30, "priority": 128, "beacon": false}`)
		}
	}
	return m, m.check()
}

// check fills in the defaults, turns text into MULTI, and says what is wrong.
func (m *Message) check() error {
	if m.Text != "" && m.Multi != "" {
		return errors.New("give text or multi, not both")
	}
	if m.Multi == "" {
		m.Multi, m.Text = MULTI(m.Text), ""
	}
	if m.Minutes == nil {
		n := 60
		m.Minutes = &n
	}
	if *m.Minutes < 0 || *m.Minutes >= forever {
		return errors.New("minutes must be 0 (until replaced) to 65534")
	}
	if m.Priority == 0 {
		m.Priority = 128
	}
	if m.Priority < 1 || m.Priority > 255 {
		return errors.New("priority must be 1 to 255")
	}
	if len(m.Multi) > 4096 {
		return errors.New("the message is too long")
	}
	_, err := encodeText(m.Multi)
	return err
}

// ShowMessage stores a message on the sign, has the sign check it, and
// shows it. slot is the changeable message number to store it in; 0 uses
// the sign's last one, unless someone else's message is there.
func (c *Client) ShowMessage(m Message, slot int) error {
	if err := m.check(); err != nil {
		return err
	}
	c.urgent.Add(1)
	c.mu.Lock()
	c.urgent.Add(-1)
	defer c.mu.Unlock()
	if m.Replaces != "" {
		v, err := c.get(currentMulti, tableSource)
		if err != nil {
			return err
		}
		if now, ok := v.showing(); !ok {
			return errors.New("the sign does not say what it shows")
		} else if now != MULTI(m.Replaces) && now != m.Replaces {
			return nil
		}
	}
	if m.Multi == "" {
		// The sign's own blank message. Number 1 has the lowest priority,
		// so that anything may follow.
		err := c.activate(m, memBlank, 1, 0)
		if err == nil || !errors.Is(err, errNoMemory) {
			return err
		}
		// Signs from before version 2 have none: show an empty message.
	}
	slot, err := c.slot(slot)
	if err != nil {
		return err
	}
	stored := m
	if m.Multi == "" {
		// While it shows, its stored priority is what others must reach. An
		// empty message keeps nothing off the sign.
		stored.Priority = 1
	}
	crc, err := c.store(stored, slot)
	if err != nil {
		return err
	}
	return c.activate(m, memChangeable, slot, crc)
}

// CheckMessage stores a message on the sign and has the sign check it, as
// ShowMessage does, without showing it.
func (c *Client) CheckMessage(m Message, slot int) error {
	if err := m.check(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	slot, err := c.slot(slot)
	if err != nil {
		return err
	}
	_, err = c.store(m, slot)
	return err
}

// slot picks where to store a message, without overwriting one that the
// sign's operators keep there unless told to use that slot.
func (c *Client) slot(slot int) (int, error) {
	chosen := slot > 0
	if !chosen {
		v, err := c.get(maxChangeable)
		if err != nil {
			return 0, err
		}
		n, _ := v.num(maxChangeable)
		if n < 1 {
			return 0, errors.New("the sign has no memory for messages of its own (changeable messages)")
		}
		slot = int(n)
	}
	row := fmt.Sprintf(".%d.%d", memChangeable, slot)
	v, err := c.get(msgStatus+row, msgOwner+row, msgMulti+row)
	if err != nil {
		return 0, err
	}
	state, _ := v.num(msgStatus + row)
	who, _ := v.bytes(msgOwner + row)
	text, _ := v.bytes(msgMulti + row)
	if !chosen && state == rowValid && len(text) > 0 && string(who) != owner {
		return 0, fmt.Errorf("message %d on the sign holds %q already; set slot to a message number that may be overwritten",
			slot, PlainText(decodeText(text)))
	}
	return slot, nil
}

// store writes a message to a slot, if it is not there already, and
// returns the checksum the sign gives it.
func (c *Client) store(m Message, slot int) (uint16, error) {
	row := fmt.Sprintf(".%d.%d", memChangeable, slot)
	text, err := encodeText(m.Multi)
	if err != nil {
		return 0, err
	}
	beacon := 0
	if m.Beacon {
		beacon = 1
	}
	if crc, ok, err := c.stored(row, text, beacon, m.Priority); err != nil || ok {
		return crc, err
	}
	if err := c.request(row, rowModifyReq, rowModifying); err != nil {
		return 0, fmt.Errorf("could not start writing message %d: %w", slot, c.underLocalControl(err))
	}
	if _, err := c.await(msgStatus+row, 10*time.Second, rowModifying); err != nil {
		return 0, fmt.Errorf("could not start writing message %d: %w", slot, err)
	}
	if err := c.set(msgMulti+row, text); err != nil {
		return 0, c.explain("the sign did not take the text", err)
	}
	if err := c.set(msgOwner+row, []byte(owner)); err != nil && !refused(err) {
		return 0, err
	}
	if err := c.set(msgPriority+row, m.Priority); err != nil {
		return 0, fmt.Errorf("could not set the priority: %w", err)
	}
	// Both are optional in older signs; a leftover beacon must go, though.
	if err := c.set(msgBeacon+row, beacon); err != nil && (m.Beacon || !refused(err)) {
		return 0, fmt.Errorf("could not set the beacon: %w", err)
	}
	if err := c.set(msgPixel+row, 0); err != nil && !refused(err) {
		return 0, err
	}
	if err := c.request(row, rowValidateReq, rowValidating, rowValid, rowError); err != nil {
		return 0, c.explain("the sign did not accept the message", err)
	}
	state, err := c.await(msgStatus+row, 10*time.Second, rowValid, rowError)
	if err != nil {
		return 0, fmt.Errorf("the sign did not finish checking the message: %w", err)
	}
	if state == rowError {
		return 0, c.explain("the sign did not accept the message", nil)
	}
	crc, ok, err := c.stored(row, text, beacon, m.Priority)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errors.New("the sign stored something other than the message sent; not showing it")
	}
	return crc, nil
}

// underLocalControl explains a refusal with the sign's local control, if
// that is on: it may then refuse any change, not only to show a message.
func (c *Client) underLocalControl(err error) error {
	if refused(err) {
		if v, gerr := c.get(controlMode); gerr == nil {
			if n, ok := v.num(controlMode); ok && n == modeLocal {
				return errors.New(activateErrors(9))
			}
		}
	}
	return err
}

// request asks for another state of a stored message.
func (c *Client) request(row string, state int, done ...int64) error {
	return c.requestState(msgStatus+row, state, done...)
}

// requestState asks for another state of a message, font or graphic. A sign refuses that
// when it is in that state already: because an earlier attempt
// broke off, or because the answer got lost and this is the second time of
// asking. Neither is an error.
func (c *Client) requestState(status string, state int, done ...int64) error {
	err := c.set(status, state)
	if err == nil || !refused(err) {
		return err
	}
	v, gerr := c.get(status)
	if gerr != nil {
		return errors.Join(err, gerr)
	}
	if n, ok := v.num(status); ok && slices.Contains(done, n) {
		return nil
	}
	return err
}

// stored reports whether a slot holds exactly this message, ready to show.
func (c *Client) stored(row string, text []byte, beacon, priority int) (uint16, bool, error) {
	v, err := c.get(msgStatus+row, msgMulti+row, msgBeacon+row, msgPriority+row, msgCRC+row)
	if err != nil {
		return 0, false, err
	}
	state, _ := v.num(msgStatus + row)
	have, _ := v.bytes(msgMulti + row)
	b, _ := v.num(msgBeacon + row)
	p, _ := v.num(msgPriority + row)
	crc, ok := v.num(msgCRC + row)
	return uint16(crc), ok && state == rowValid && bytes.Equal(have, text) && int(b) == beacon && int(p) == priority, nil
}

// await reads an object until it has one of the values wanted.
func (c *Client) await(oid string, limit time.Duration, want ...int64) (int64, error) {
	deadline := time.Now().Add(limit)
	for {
		v, err := c.get(oid)
		if err != nil {
			return 0, err
		}
		n, ok := v.num(oid)
		for _, w := range want {
			if ok && n == w {
				return n, nil
			}
		}
		if time.Now().After(deadline) {
			return n, errors.New("no answer in time")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// explain adds what the sign says is wrong with a message's markup.
func (c *Client) explain(what string, err error) error {
	v, gerr := c.get(validateError, multiError, multiErrorPos)
	if gerr != nil {
		return fmt.Errorf("%s: %w", what, errors.Join(err, gerr))
	}
	if n, ok := v.num(multiError); ok && n != 2 {
		what += ": " + multiErrors(n)
		if p, ok := v.num(multiErrorPos); ok && p > 0 {
			what += fmt.Sprintf(", at character %d", p+1)
		}
		return errors.New(what)
	}
	if n, ok := v.num(validateError); ok && n != 2 {
		return errors.New(what + ": " + validateErrors(n))
	}
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return errors.New(what)
}

// errNoMemory means the sign has no messages of the type asked for.
var errNoMemory = errors.New("could not show the message: the sign lacks that kind of message")

// activate shows a stored message.
func (c *Client) activate(m Message, memory byte, number int, crc uint16) error {
	if err := c.connect(); err != nil {
		return err
	}
	minutes := *m.Minutes
	if minutes == 0 || memory == memBlank {
		minutes = forever
	}
	code := binary.BigEndian.AppendUint16(nil, uint16(minutes))
	code = append(code, byte(m.Priority), memory)
	code = binary.BigEndian.AppendUint16(code, uint16(number))
	code = binary.BigEndian.AppendUint16(code, crc)
	// Versions 1 to 3 want the sender's address at the end; version 4 has
	// another object without it, and may lack the first.
	err := c.set(activate, append(append([]byte{}, code...), c.localIP()...))
	var se *setError
	if errors.As(err, &se) && (se.code == gosnmp.NoSuchName || se.code == gosnmp.NoAccess || se.code == gosnmp.NotWritable) {
		if v4 := c.set(activateV4, code); v4 == nil || !refused(v4) {
			err = v4
		}
	}
	if err != nil && !refused(err) {
		return err
	}
	if err != nil {
		v, gerr := c.get(activateError)
		if gerr != nil {
			return errors.Join(err, gerr)
		}
		switch n, ok := v.num(activateError); {
		case ok && memory == memBlank && (n == 5 || n == 6):
			return errNoMemory
		case ok && n == 3:
			return ErrOutranked
		case ok && n == 8:
			return c.explain("could not show the message", err)
		case ok && n != 2:
			return errors.New("could not show the message: " + activateErrors(n))
		}
		return fmt.Errorf("could not show the message: %w", err)
	}
	// Signs with moving parts take a while and say how it went.
	v, err := c.get(activateState)
	if err != nil {
		return err
	}
	if n, ok := v.num(activateState); ok && n == 4 {
		n, err := c.await(activateState, 30*time.Second, 1, 2, 3)
		if err != nil {
			return errors.New("the sign is still changing after 30 seconds")
		}
		if n == 3 {
			return errors.New("the sign could not finish changing its display")
		}
	}
	id := append([]byte{memory}, code[4:8]...)
	v, err = c.get(tableSource)
	if err != nil {
		return err
	}
	have, ok := v.bytes(tableSource)
	if blank := memory == memBlank && len(have) > 0 && have[0] == memBlank; ok && !blank && !bytes.Equal(have, id) {
		return errors.New("the sign took the message but shows another one")
	}
	return nil
}

func (c *Client) localIP() []byte {
	if a, ok := c.snmp.Conn.LocalAddr().(*net.UDPAddr); ok {
		if ip := a.IP.To4(); ip != nil {
			return ip
		}
	}
	return []byte{0, 0, 0, 0}
}
