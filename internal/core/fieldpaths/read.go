package fieldpaths

import (
	"math/big"
	"strings"
)

// part is one piece of a path as it was read: the step it is, where the next piece
// starts, and (for a plain name) whether a dot led it. It is what the Python's pattern
// for a part matches, read by hand, since positions here count characters, not bytes:
//
//	(\.)?([^.\[\]\s"']+)  |  \[(-?[0-9]+)\]  |  \[\]  |  \["((?:[^"\\]|\\.)*)"\]  |  \['...'\]
type part struct {
	step Step
	end  int
	name bool
	dot  bool
}

// readPart is the part of text that starts at start, and whether there is one.
func readPart(text []rune, start int) (part, bool) {
	if found, ok := readName(text, start); ok {
		return found, true
	}
	if start+1 >= len(text) || text[start] != '[' {
		return part{}, false
	}
	switch next := text[start+1]; {
	case next == ']':
		return part{step: Every(), end: start + 2}, true
	case next == '"' || next == '\'':
		return readQuoted(text, start, next)
	}
	return readIndex(text, start)
}

// readName is a plain name, with the dot before it if there is one. A dot with no name
// after it is no part at all.
func readName(text []rune, start int) (part, bool) {
	dot := start < len(text) && text[start] == '.'
	from := start
	if dot {
		from++
	}
	end := from
	for end < len(text) && isPlain(text[end]) {
		end++
	}
	if end == from {
		return part{}, false
	}
	return part{step: Key(string(text[from:end])), end: end, name: true, dot: dot}, true
}

// readIndex is an item's number in brackets: [0], [-1]. Its digits are ASCII's alone.
func readIndex(text []rune, start int) (part, bool) {
	from := start + 1
	end := from
	if end < len(text) && text[end] == '-' {
		end++
	}
	digits := end
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end == digits || end >= len(text) || text[end] != ']' {
		return part{}, false
	}
	step := Step{kind: indexStep, index: wholeNumber(string(text[from:end]))}
	return part{step: step, end: end + 1}, true
}

// wholeNumber is digits as Python's int writes them back: no sign or zeros a number does
// not need, so [-0] is [0] and [007] is [7], however long the number.
func wholeNumber(digits string) string {
	number, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return digits
	}
	return number.String()
}

// readQuoted is a key in brackets and quotes: ["a.b"], ['a b']. A backslash takes the
// character after it as it is, so a quote or a backslash can be part of the key.
func readQuoted(text []rune, start int, quote rune) (part, bool) {
	var key strings.Builder
	position := start + 2
	for position < len(text) && text[position] != quote {
		if text[position] == '\\' {
			position++
			if position == len(text) {
				return part{}, false
			}
		}
		key.WriteRune(text[position])
		position++
	}
	if position+1 >= len(text) || text[position+1] != ']' {
		return part{}, false
	}
	return part{step: Key(key.String()), end: position + 2}, true
}

// isPlainKey reports whether a key can be written plainly in a path: anything else goes
// in brackets and quotes.
func isPlainKey(key string) bool {
	if key == "" {
		return false
	}
	for _, char := range key {
		if !isPlain(char) {
			return false
		}
	}
	return true
}

// isPlain reports whether a character can be part of a plain name.
func isPlain(char rune) bool {
	switch char {
	case '.', '[', ']', '"', '\'':
		return false
	}
	return !isSpace(char)
}

// isSpace reports whether a character is white space as Python's \s and str.strip take
// it, which is Unicode's White_Space with the four separators U+001C to U+001F. Go's own
// \s is ASCII's alone, and unicode.IsSpace leaves those four out.
func isSpace(char rune) bool {
	switch {
	case char >= 0x09 && char <= 0x0d, char >= 0x1c && char <= 0x20:
		return true
	case char == 0x85, char == 0xa0, char == 0x1680:
		return true
	case char >= 0x2000 && char <= 0x200a:
		return true
	case char == 0x2028, char == 0x2029, char == 0x202f, char == 0x205f, char == 0x3000:
		return true
	}
	return false
}
