// Package lorawan is a LoRaWAN 1.0.x network server for Class A devices,
// written from the public LoRaWAN specification and regional parameters.
// Gateways connect with the Semtech UDP packet forwarder protocol. It
// handles over-the-air joins and ABP sessions, checks and decrypts
// uplinks, answers confirmed uplinks, and sends queued downlinks in the
// receive windows that follow each uplink.
package lorawan

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// EUI is a 64-bit extended unique identifier, written big-endian in hex
// (as printed on device labels) and sent little-endian on the air.
type EUI [8]byte

func (e EUI) String() string { return strings.ToUpper(hex.EncodeToString(e[:])) }

// ParseEUI reads 16 hex digits, with or without separators.
func ParseEUI(s string) (EUI, error) {
	var e EUI
	b, err := hex.DecodeString(stripSep(s))
	if err != nil || len(b) != 8 {
		return e, fmt.Errorf("%q is not an EUI (16 hex digits)", s)
	}
	copy(e[:], b)
	return e, nil
}

// Key is an AES-128 key.
type Key [16]byte

func (k Key) String() string { return strings.ToUpper(hex.EncodeToString(k[:])) }

// ParseKey reads 32 hex digits.
func ParseKey(s string) (Key, error) {
	var k Key
	b, err := hex.DecodeString(stripSep(s))
	if err != nil || len(b) != 16 {
		return k, errors.New("a key is 32 hex digits")
	}
	copy(k[:], b)
	return k, nil
}

// DevAddr is a device's 32-bit network address, written big-endian.
type DevAddr [4]byte

func (a DevAddr) String() string { return strings.ToUpper(hex.EncodeToString(a[:])) }

// ParseDevAddr reads 8 hex digits.
func ParseDevAddr(s string) (DevAddr, error) {
	var a DevAddr
	b, err := hex.DecodeString(stripSep(s))
	if err != nil || len(b) != 4 {
		return a, fmt.Errorf("%q is not a device address (8 hex digits)", s)
	}
	copy(a[:], b)
	return a, nil
}

func stripSep(s string) string {
	return strings.NewReplacer(":", "", "-", "", " ", "").Replace(strings.TrimSpace(s))
}

// reversed returns b in the opposite byte order (EUIs and addresses are
// little-endian on the air).
func reversed(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[len(b)-1-i] = b[i]
	}
	return out
}

// ---- AES-CMAC (RFC 4493) ----

func shiftLeft(b []byte) []byte {
	out := make([]byte, len(b))
	var carry byte
	for i := len(b) - 1; i >= 0; i-- {
		out[i] = b[i]<<1 | carry
		carry = b[i] >> 7
	}
	return out
}

func subkeys(c cipher.Block) (k1, k2 []byte) {
	l := make([]byte, 16)
	c.Encrypt(l, l)
	k1 = shiftLeft(l)
	if l[0]&0x80 != 0 {
		k1[15] ^= 0x87
	}
	k2 = shiftLeft(k1)
	if k1[0]&0x80 != 0 {
		k2[15] ^= 0x87
	}
	return
}

// cmac computes AES-CMAC of msg under key.
func cmac(key Key, msg []byte) [16]byte {
	c, _ := aes.NewCipher(key[:])
	k1, k2 := subkeys(c)
	n := (len(msg) + 15) / 16
	complete := n > 0 && len(msg)%16 == 0
	if n == 0 {
		n = 1
	}
	last := make([]byte, 16)
	if complete {
		copy(last, msg[16*(n-1):])
		subtle.XORBytes(last, last, k1)
	} else {
		rest := msg[16*(n-1):]
		copy(last, rest)
		last[len(rest)] = 0x80
		subtle.XORBytes(last, last, k2)
	}
	x := make([]byte, 16)
	for i := 0; i < n-1; i++ {
		subtle.XORBytes(x, x, msg[16*i:16*i+16])
		c.Encrypt(x, x)
	}
	subtle.XORBytes(x, x, last)
	c.Encrypt(x, x)
	var out [16]byte
	copy(out[:], x)
	return out
}

// ---- LoRaWAN 1.0.x ----

const (
	dirUp   = 0
	dirDown = 1
)

// block builds the B0 (MIC) or Ai (encryption) block.
func block(first byte, dir byte, addr DevAddr, fcnt uint32, last byte) []byte {
	b := make([]byte, 16)
	b[0] = first
	b[5] = dir
	copy(b[6:10], reversed(addr[:]))
	binary.LittleEndian.PutUint32(b[10:14], fcnt)
	b[15] = last
	return b
}

// dataMIC is the MIC of a data frame (msg is MHDR through FRMPayload).
func dataMIC(key Key, dir byte, addr DevAddr, fcnt uint32, msg []byte) [4]byte {
	b0 := block(0x49, dir, addr, fcnt, byte(len(msg)))
	m := cmac(key, append(b0, msg...))
	return [4]byte{m[0], m[1], m[2], m[3]}
}

// cryptPayload encrypts or decrypts FRMPayload (the same operation).
func cryptPayload(key Key, dir byte, addr DevAddr, fcnt uint32, data []byte) []byte {
	c, _ := aes.NewCipher(key[:])
	out := make([]byte, len(data))
	s := make([]byte, 16)
	for i := 0; i*16 < len(data); i++ {
		a := block(0x01, dir, addr, fcnt, byte(i+1))
		c.Encrypt(s, a)
		end := min(len(data), i*16+16)
		subtle.XORBytes(out[i*16:end], data[i*16:end], s)
	}
	return out
}

// joinMIC is the MIC of a join request or the plaintext join accept.
func joinMIC(key Key, msg []byte) [4]byte {
	m := cmac(key, msg)
	return [4]byte{m[0], m[1], m[2], m[3]}
}

// sessionKeys derives NwkSKey and AppSKey after a join.
func sessionKeys(appKey Key, joinNonce [3]byte, netID [3]byte, devNonce uint16) (nwk, app Key) {
	c, _ := aes.NewCipher(appKey[:])
	b := make([]byte, 16)
	copy(b[1:4], joinNonce[:])
	copy(b[4:7], netID[:])
	binary.LittleEndian.PutUint16(b[7:9], devNonce)
	b[0] = 0x01
	c.Encrypt(nwk[:], b)
	b[0] = 0x02
	c.Encrypt(app[:], b)
	return
}

// encryptJoinAccept "encrypts" a join accept the way the spec says: with
// the AES decrypt operation, so the device can use encrypt to read it.
func encryptJoinAccept(appKey Key, plain []byte) []byte {
	c, _ := aes.NewCipher(appKey[:])
	out := make([]byte, len(plain))
	for i := 0; i < len(plain); i += 16 {
		c.Decrypt(out[i:i+16], plain[i:i+16])
	}
	return out
}

// decryptJoinAccept is the device side, for the simulator and tests.
func decryptJoinAccept(appKey Key, enc []byte) []byte {
	c, _ := aes.NewCipher(appKey[:])
	out := make([]byte, len(enc))
	for i := 0; i < len(enc); i += 16 {
		c.Encrypt(out[i:i+16], enc[i:i+16])
	}
	return out
}
