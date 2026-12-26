package ntcip

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// MULTI is the markup messages on signs are written in: text with tags in
// square brackets, such as [nl] for a new line and [np] for a new page.

// MULTI writes plain text as MULTI. A line break starts a new line, an
// empty line a new page.
func MULTI(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	text = strings.NewReplacer("[", "[[", "]", "]]").Replace(text)
	var pages []string
	for _, p := range strings.Split(text, "\n\n") {
		if p = strings.Trim(p, "\n"); p != "" {
			pages = append(pages, strings.ReplaceAll(p, "\n", "[nl]"))
		}
	}
	return strings.Join(pages, "[np]")
}

// PlainText is what a MULTI message says, without its formatting.
func PlainText(multi string) string {
	var b strings.Builder
	for i := 0; i < len(multi); i++ {
		switch rest := multi[i:]; {
		case strings.HasPrefix(rest, "[["), strings.HasPrefix(rest, "]]"):
			b.WriteByte(multi[i])
			i++
		case multi[i] == '[':
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return b.String()
			}
			switch tag := strings.ToLower(rest[1:end]); {
			case strings.HasPrefix(tag, "nl"):
				b.WriteByte('\n')
			case tag == "np":
				b.WriteString("\n\n")
			case strings.HasPrefix(tag, "tr"):
				// Version 2's rectangles hold text of their own.
				if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") {
					b.WriteByte('\n')
				}
			case strings.HasPrefix(tag, "mv"):
				if p := strings.SplitN(rest[1:end], ",", 4); len(p) == 4 {
					b.WriteString(p[3])
				}
			}
			i += end
		default:
			b.WriteByte(multi[i])
		}
	}
	return strings.TrimSpace(b.String())
}

// encodeText turns text into the 8-bit characters signs use (Latin-1).
func encodeText(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 0x20 || r > 0xff || r >= 0x7f && r < 0xa0 {
			return nil, errors.New("signs only take Latin letters, digits and common signs; found " + strings.TrimSpace(string(r)))
		}
		out = append(out, byte(r))
	}
	return out, nil
}

func decodeText(b []byte) string {
	if utf8.Valid(b) {
		return strings.ReplaceAll(string(b), "\x00", "")
	}
	out := make([]rune, 0, len(b))
	for _, c := range b {
		if c != 0 {
			out = append(out, rune(c))
		}
	}
	return string(out)
}

// messageCRC is the checksum NTCIP 1203 gives a message: the ISO/IEC 3309
// CRC-16 of its text, beacon and pixel service settings, as the number
// whose bytes are in the order they are sent.
func messageCRC(multi []byte, beacon, pixelService byte) uint16 {
	crc := uint16(0xffff)
	for _, b := range append(append([]byte{}, multi...), beacon, pixelService) {
		crc ^= uint16(b)
		for range 8 {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0x8408
			} else {
				crc >>= 1
			}
		}
	}
	crc = ^crc
	return crc<<8 | crc>>8
}
