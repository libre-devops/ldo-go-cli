package jsonschema

import (
	"strings"
	"unicode/utf8"
)

// unquote is text with each %XX escape replaced by the character it stands for, as
// Python's urllib.parse.unquote reads it: the escapes in a run of ASCII are bytes of UTF-8,
// what is not UTF-8 among them becomes U+FFFD, and a % that is not an escape stays.
func unquote(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var out strings.Builder
	start := 0
	for start < len(text) {
		end := start
		for end < len(text) && text[end] < utf8.RuneSelf {
			end++
		}
		out.WriteString(decoded(unquoteBytes(text[start:end])))
		start = end
		for end < len(text) && text[end] >= utf8.RuneSelf {
			end++
		}
		out.WriteString(text[start:end]) // what is not ASCII is kept as it is
		start = end
	}
	return out.String()
}

// unquoteBytes is a run of ASCII with its %XX escapes made the bytes they name.
func unquoteBytes(text string) []byte {
	bits := strings.Split(text, "%")
	found := []byte(bits[0])
	for _, bit := range bits[1:] {
		if len(bit) >= 2 && isHex(bit[0]) && isHex(bit[1]) {
			found = append(found, hexValue(bit[0])<<4|hexValue(bit[1]))
			found = append(found, bit[2:]...)
			continue
		}
		found = append(found, '%')
		found = append(found, bit...)
	}
	return found
}

func isHex(char byte) bool {
	return char >= '0' && char <= '9' || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F'
}

func hexValue(char byte) byte {
	switch {
	case char >= 'a':
		return char - 'a' + 10
	case char >= 'A':
		return char - 'A' + 10
	}
	return char - '0'
}

// decoded is bytes read as UTF-8, with U+FFFD for each run of bytes that is not, as
// Python's decode(errors="replace") counts them: the longest start of a character that
// could have gone on is one run, and any other byte a run of its own.
func decoded(found []byte) string {
	var out strings.Builder
	for len(found) > 0 {
		char, width := utf8.DecodeRune(found)
		if char != utf8.RuneError || width > 1 {
			out.WriteRune(char)
			found = found[width:]
			continue
		}
		out.WriteRune(utf8.RuneError)
		found = found[brokenWidth(found):]
	}
	return out.String()
}

// brokenWidth is how many bytes at the start of found, which do not start with a whole
// character, are one broken one: the lead byte and the bytes after it that could follow it.
func brokenWidth(found []byte) int {
	lead := found[0]
	low, high := byte(0x80), byte(0xbf) // what the second byte may be
	more := 0
	switch {
	case lead >= 0xc2 && lead <= 0xdf:
		more = 1
	case lead >= 0xe0 && lead <= 0xef:
		more = 2
		if lead == 0xe0 {
			low = 0xa0
		}
		if lead == 0xed {
			high = 0x9f
		}
	case lead >= 0xf0 && lead <= 0xf4:
		more = 3
		if lead == 0xf0 {
			low = 0x90
		}
		if lead == 0xf4 {
			high = 0x8f
		}
	default:
		return 1
	}
	width := 1
	for width <= more && width < len(found) {
		next := found[width]
		if next < low || next > high {
			break
		}
		low, high = 0x80, 0xbf
		width++
	}
	return width
}
