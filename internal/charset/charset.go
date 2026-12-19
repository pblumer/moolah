// Package charset turns the bytes of a text file into UTF-8.
package charset

import (
	"bytes"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// windows1252 has the characters for the bytes 0x80 to 0x9f.
var windows1252 = []rune("€\uFFFD‚ƒ„…†‡ˆ‰Š‹Œ\uFFFDŽ\uFFFD\uFFFD‘’“”•–—˜™š›œ\uFFFDžŸ")

// Decode finds the encoding and never fails: bytes that are neither marked nor
// valid UTF-8 are read as Windows-1252, which includes ISO 8859-1 letters.
func Decode(data []byte) (text, encoding string) {
	switch {
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		return strings.ToValidUTF8(string(data[3:]), "\uFFFD"), "UTF-8 with byte order mark"
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		return decode16(data[2:], 0, 1), "UTF-16, little endian"
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		return decode16(data[2:], 1, 0), "UTF-16, big endian"
	case !utf8.Valid(data):
		var b strings.Builder
		b.Grow(len(data) + len(data)/8)
		for _, c := range data {
			if c >= 0x80 && c < 0xa0 {
				b.WriteRune(windows1252[c-0x80])
			} else {
				b.WriteRune(rune(c))
			}
		}
		return b.String(), "not UTF-8, read as Windows-1252"
	}
	for _, c := range data {
		if c >= 0x80 {
			return string(data), "UTF-8"
		}
	}
	return string(data), "ASCII only"
}

func decode16(data []byte, low, high int) string {
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = uint16(data[2*i+low]) | uint16(data[2*i+high])<<8
	}
	return string(utf16.Decode(units))
}
