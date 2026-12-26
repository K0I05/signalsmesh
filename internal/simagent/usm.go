package simagent

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"strings"
	"time"
)

// User is who may use SNMP version 3, with the user-based security model
// (RFC 3414, with SHA-2 from RFC 7860 and AES from RFC 3826). Every message
// must be signed and encrypted.
type User struct {
	Name     string
	engine   []byte
	boots    uint32
	started  time.Time
	hash     func() hash.Hash
	digest   int // bytes of it that a message carries
	auth     []byte
	priv     []byte
	mistakes map[int]uint32 // by the last number of the counter's OID
}

// NewUser makes the keys. Auth is SHA, SHA256 or SHA512, and priv AES or
// AES256. Engine names the device.
func NewUser(name, auth, authPassword, priv, privPassword, engine string) (*User, error) {
	u := &User{Name: name, started: time.Now(), mistakes: map[int]uint32{}}
	if name == "" || len(name) > 32 {
		return nil, errors.New("the user name must have 1 to 32 characters")
	}
	if len(authPassword) < 8 || len(privPassword) < 8 {
		return nil, errors.New("passwords need at least 8 characters")
	}
	switch strings.ToUpper(auth) {
	case "SHA":
		u.hash, u.digest = sha1.New, 12
	case "SHA256":
		u.hash, u.digest = sha256.New, 24
	case "SHA512":
		u.hash, u.digest = sha512.New, 48
	default:
		return nil, errors.New("authentication must be SHA, SHA256 or SHA512")
	}
	size := map[string]int{"AES": 16, "AES256": 32}[strings.ToUpper(priv)]
	if size == 0 {
		return nil, errors.New("encryption must be AES or AES256")
	}
	// NEMA's enterprise number, and a text.
	u.engine = append([]byte{0x80, 0, 1206 >> 8, 1206 & 0xff, 4}, engine[:min(len(engine), 27)]...)
	// Restarts must count up, so go by the clock.
	u.boots = uint32(u.started.Unix()/10) & (1<<31 - 1)
	u.auth = u.key(authPassword)
	u.priv = u.key(privPassword)
	for len(u.priv) < size { // SHA-1 is too short for AES-256
		h := u.hash()
		h.Write(u.priv)
		u.priv = h.Sum(u.priv)
	}
	u.priv = u.priv[:size]
	return u, nil
}

// key turns a password into the key for this device (RFC 3414, A.2).
func (u *User) key(password string) []byte {
	h := u.hash()
	const length = 1 << 20
	h.Write([]byte(strings.Repeat(password, length/len(password)+1)[:length]))
	k := h.Sum(nil)
	h.Reset()
	h.Write(k)
	h.Write(u.engine)
	h.Write(k)
	return h.Sum(nil)
}

// Restart is what a reboot does to the clock of the security model.
func (u *User) Restart() {
	u.boots++
	u.started = time.Now()
}

func (u *User) time() uint32 { return uint32(time.Since(u.started) / time.Second) }

// message is a request that passed the checks.
type message struct {
	u       *User
	id      []byte // as it came
	context []byte // engine ID and name, as they came
	pdu     []byte
}

// Tags of BER.
const (
	tagInteger  = 0x02
	tagOctets   = 0x04
	tagOID      = 0x06
	tagSequence = 0x30
	tagCounter  = 0x41
	tagReport   = 0xa8
)

func tlv(tag byte, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	out := []byte{tag}
	switch n := len(body); {
	case n < 0x80:
		out = append(out, byte(n))
	case n < 0x100:
		out = append(out, 0x81, byte(n))
	default:
		out = append(out, 0x82, byte(n>>8), byte(n))
	}
	return append(out, body...)
}

func integer(tag byte, n uint32) []byte {
	b := binary.BigEndian.AppendUint32([]byte{0}, n)
	for len(b) > 1 && b[0] == 0 && b[1] < 0x80 {
		b = b[1:]
	}
	return tlv(tag, b)
}

// reader takes elements off a buffer; err is set once one is malformed.
type reader struct {
	b   []byte
	err error
}

func (r *reader) next(tag byte) []byte {
	whole, head := r.element()
	if r.err == nil && whole[0] != tag {
		r.err = fmt.Errorf("tag %#x where %#x belongs", whole[0], tag)
	}
	if r.err != nil {
		return nil
	}
	return whole[head:]
}

func (r *reader) element() (whole []byte, head int) {
	bad := func() ([]byte, int) { r.err = errors.New("message cut short"); return nil, 0 }
	if r.err != nil {
		return nil, 0
	}
	if len(r.b) < 2 {
		return bad()
	}
	n, head := int(r.b[1]), 2
	if n >= 0x80 {
		k := n & 0x7f
		if k < 1 || k > 3 || len(r.b) < 2+k {
			return bad()
		}
		n = 0
		for _, c := range r.b[2 : 2+k] {
			n = n<<8 | int(c)
		}
		head += k
	}
	if len(r.b) < head+n {
		return bad()
	}
	whole, r.b = r.b[:head+n], r.b[head+n:]
	return whole, head
}

func (r *reader) integer() uint32 {
	n := uint32(0)
	b := r.next(tagInteger)
	if len(b) > 5 {
		r.err = errors.New("number too long")
	}
	for _, c := range b {
		n = n<<8 | uint32(c)
	}
	return n
}

func isVersion3(b []byte) bool {
	r := reader{b: b}
	r = reader{b: r.next(tagSequence), err: r.err}
	return r.integer() == 3 && r.err == nil
}

const (
	flagAuth       = 1
	flagPriv       = 2
	flagReportable = 4
	userModel      = 3
)

// The counters that a report gives (usmStats), by their last number.
const (
	wrongLevel    = 1
	outsideTime   = 2
	unknownUser   = 3
	unknownID     = 4
	wrongDigest   = 5
	undecryptable = 6
)

var mistakeNames = map[int]string{wrongLevel: "refused: must be signed and encrypted", outsideTime: "told the time (version 3)",
	unknownUser: "refused: unknown user", unknownID: "told its engine ID (version 3)", wrongDigest: "refused: wrong password or method for signing",
	undecryptable: "refused: could not be decrypted"}

// open checks and decrypts a message. Otherwise why says what is wrong and
// report is what to answer, if anything.
func (u *User) open(b []byte) (m *message, report []byte, why string) {
	r := reader{b: b}
	msg := reader{b: r.next(tagSequence), err: r.err}
	msg.integer() // version
	head := reader{b: msg.next(tagSequence), err: msg.err}
	id := tlv(tagInteger, head.next(tagInteger))
	head.integer() // longest answer
	flags := head.next(tagOctets)
	model := head.integer()
	params := msg.next(tagOctets)
	sec := reader{b: params, err: errors.Join(head.err, msg.err)}
	sec = reader{b: sec.next(tagSequence), err: sec.err}
	engine := sec.next(tagOctets)
	boots, at := sec.integer(), sec.integer()
	name := sec.next(tagOctets)
	digest := sec.next(tagOctets)
	salt := sec.next(tagOctets)
	data := msg.b
	if sec.err != nil || len(flags) != 1 || model != userModel {
		return nil, nil, "not understood (version 3)"
	}
	wrong := func(what int, signed bool) (*message, []byte, string) {
		u.mistakes[what]++
		if flags[0]&flagReportable == 0 {
			return nil, nil, mistakeNames[what]
		}
		// The request ID is only known when it wasn't encrypted.
		request := integer(tagInteger, 0)
		if flags[0]&flagPriv == 0 {
			r := reader{b: data}
			scoped := reader{b: r.next(tagSequence), err: r.err}
			scoped.next(tagOctets)
			scoped.next(tagOctets)
			if whole, h := scoped.element(); scoped.err == nil {
				pdu := reader{b: whole[h:]}
				if n := pdu.next(tagInteger); pdu.err == nil {
					request = tlv(tagInteger, n)
				}
			}
		}
		oid := tlv(tagOID, []byte{0x2b, 6, 1, 6, 3, 15, 1, 1, byte(what), 0})
		pdu := tlv(tagReport, request, integer(tagInteger, 0), integer(tagInteger, 0),
			tlv(tagSequence, tlv(tagSequence, oid, integer(tagCounter, u.mistakes[what]))))
		level := byte(0)
		if signed {
			level = flagAuth
		}
		out, err := u.wrap(id, name, level, tlv(tagSequence, tlv(tagOctets, u.engine), tlv(tagOctets), pdu))
		if err != nil {
			return nil, nil, err.Error()
		}
		return nil, out, mistakeNames[what]
	}
	if !bytes.Equal(engine, u.engine) {
		return wrong(unknownID, false)
	}
	if string(name) != u.Name {
		return wrong(unknownUser, false)
	}
	if flags[0]&(flagAuth|flagPriv) != flagAuth|flagPriv {
		return wrong(wrongLevel, false)
	}
	// The digest is of the message with zeros in its place.
	if len(digest) != u.digest {
		return wrong(wrongDigest, false)
	}
	sent := bytes.Clone(digest)
	clear(digest)
	if !hmac.Equal(sent, u.sign(b)) {
		return wrong(wrongDigest, false)
	}
	if off := int64(at) - int64(u.time()); boots != u.boots || off > 150 || off < -150 {
		return wrong(outsideTime, true)
	}
	msg = reader{b: data}
	secret := msg.next(tagOctets)
	if msg.err != nil || len(salt) != 8 {
		return wrong(undecryptable, false)
	}
	plain, err := u.crypt(cipher.NewCFBDecrypter, boots, at, salt, secret)
	if err != nil {
		return wrong(undecryptable, false)
	}
	r = reader{b: plain}
	scoped := reader{b: r.next(tagSequence), err: r.err}
	ctx := bytes.Join([][]byte{tlv(tagOctets, scoped.next(tagOctets)), tlv(tagOctets, scoped.next(tagOctets))}, nil)
	if scoped.err != nil {
		return wrong(undecryptable, false)
	}
	return &message{u: u, id: id, context: ctx, pdu: scoped.b}, nil, ""
}

func (u *User) sign(b []byte) []byte {
	h := hmac.New(u.hash, u.auth)
	h.Write(b)
	return h.Sum(nil)[:u.digest]
}

//lint:ignore SA1019 SNMP uses CFB, and signs the message itself.
func (u *User) crypt(mode func(cipher.Block, []byte) cipher.Stream, boots, at uint32, salt, in []byte) ([]byte, error) {
	block, err := aes.NewCipher(u.priv)
	if err != nil {
		return nil, err
	}
	iv := binary.BigEndian.AppendUint32(nil, boots)
	iv = append(binary.BigEndian.AppendUint32(iv, at), salt...)
	out := make([]byte, len(in))
	mode(block, iv).XORKeyStream(out, in)
	return out, nil
}

// wrap makes a message of a scoped PDU. A report goes to whatever name the
// request had, also one that isn't the user's.
func (u *User) wrap(id, name []byte, level byte, scoped []byte) ([]byte, error) {
	boots, at := u.boots, u.time()
	digest, salt := []byte{}, []byte{}
	if level&flagAuth != 0 {
		digest = make([]byte, u.digest)
	}
	if level&flagPriv != 0 {
		salt = make([]byte, 8)
		rand.Read(salt)
		secret, err := u.crypt(cipher.NewCFBEncrypter, boots, at, salt, scoped)
		if err != nil {
			return nil, err
		}
		scoped = tlv(tagOctets, secret)
	}
	build := func() []byte {
		return tlv(tagSequence, integer(tagInteger, 3),
			tlv(tagSequence, id, integer(tagInteger, 65507), tlv(tagOctets, []byte{level}), integer(tagInteger, userModel)),
			tlv(tagOctets, tlv(tagSequence, tlv(tagOctets, u.engine), integer(tagInteger, boots), integer(tagInteger, at),
				tlv(tagOctets, name), tlv(tagOctets, digest), tlv(tagOctets, salt))),
			scoped)
	}
	out := build()
	if len(digest) > 0 {
		digest = u.sign(out)
		out = build()
	}
	return out, nil
}

// asVersion2 is the request inside, as a version 2c message.
func (m *message) asVersion2() []byte {
	return tlv(tagSequence, integer(tagInteger, 1), tlv(tagOctets), m.pdu)
}

// seal turns a version 2c answer into the answer to this message.
func (m *message) seal(b []byte) ([]byte, error) {
	r := reader{b: b}
	r = reader{b: r.next(tagSequence), err: r.err}
	r.next(tagInteger)
	r.next(tagOctets)
	if r.err != nil {
		return nil, r.err
	}
	return m.u.wrap(m.id, []byte(m.u.Name), flagAuth|flagPriv, tlv(tagSequence, m.context, r.b))
}
