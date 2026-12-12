package logicapps

import (
	"strings"
	"unicode/utf8"
)

// Percent-encoding as Python's urllib.parse does it, for encodeUriComponent() and
// decodeUriComponent().

const upperHex = "0123456789ABCDEF"

// quoteAll is urllib.parse.quote(text, safe=""): every byte of the text's UTF-8 written
// %XX, but for letters, digits and "_.-~".
func quoteAll(text string) string {
	var out strings.Builder
	for index := 0; index < len(text); index++ {
		char := text[index]
		if isUnreserved(char) {
			out.WriteByte(char)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(upperHex[char>>4])
		out.WriteByte(upperHex[char&0x0f])
	}
	return out.String()
}

func isUnreserved(char byte) bool {
	return (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') ||
		char == '_' || char == '.' || char == '-' || char == '~'
}

// unquote is urllib.parse.unquote(text): each %XX as the byte it names, the bytes read as
// UTF-8. Each run of ASCII is decoded on its own, so an escape cannot join with a
// character written out beside it, and bytes that are not UTF-8 become U+FFFD.
func unquote(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	var out strings.Builder
	start := 0
	for start < len(text) {
		end := start
		for end < len(text) && text[end] < 0x80 {
			end++
		}
		out.WriteString(decodeReplacing(unquoteBytes(text[start:end])))
		start = end
		for end < len(text) && text[end] >= 0x80 {
			end++
		}
		out.WriteString(text[start:end])
		start = end
	}
	return out.String()
}

// unquoteBytes is ASCII text with each %XX as its byte; a % with no two hex digits after
// it stays as written.
func unquoteBytes(text string) []byte {
	bits := strings.Split(text, "%")
	out := []byte(bits[0])
	for _, bit := range bits[1:] {
		if len(bit) >= 2 && digitValue(bit[0]) < 16 && digitValue(bit[1]) < 16 {
			out = append(out, byte(digitValue(bit[0])<<4|digitValue(bit[1])))
			out = append(out, bit[2:]...)
			continue
		}
		out = append(out, '%')
		out = append(out, bit...)
	}
	return out
}

// decodeReplacing is bytes.decode("utf-8", "replace"): each stretch that is not UTF-8
// becomes one U+FFFD, a stretch being as much of a character as was right before it went
// wrong, as Python's decoder counts it.
func decodeReplacing(data []byte) string {
	var out strings.Builder
	for index := 0; index < len(data); {
		if data[index] < 0x80 {
			out.WriteByte(data[index])
			index++
			continue
		}
		char, size := utf8.DecodeRune(data[index:])
		if char != utf8.RuneError || size > 1 {
			out.WriteRune(char)
			index += size
			continue
		}
		out.WriteRune(utf8.RuneError)
		index += invalidLength(data[index:])
	}
	return out.String()
}

func isContinuation(char byte) bool { return char >= 0x80 && char < 0xc0 }

// invalidLength is how many bytes at the start of data, which do not start a character,
// Python's decoder replaces as one.
func invalidLength(data []byte) int {
	first := data[0]
	var need int
	switch {
	case first < 0xc2:
		return 1
	case first < 0xe0:
		need = 2
	case first < 0xf0:
		need = 3
	case first < 0xf5:
		need = 4
	default:
		return 1
	}
	if len(data) < 2 {
		return len(data) // the data ends inside a character
	}
	second := data[1]
	if !isContinuation(second) || !secondAllowed(first, second) {
		return 1
	}
	for index := 2; index < need; index++ {
		if index >= len(data) {
			return len(data)
		}
		if !isContinuation(data[index]) {
			return index
		}
	}
	return 1
}

// secondAllowed reports whether second may follow first in UTF-8: the pairs that would
// write a character the long way round, a surrogate, or one past U+10FFFF, may not.
func secondAllowed(first, second byte) bool {
	switch first {
	case 0xe0:
		return second >= 0xa0
	case 0xed:
		return second < 0xa0
	case 0xf0:
		return second >= 0x90
	case 0xf4:
		return second < 0x90
	}
	return true
}
