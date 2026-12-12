package jsontext

import (
	"sort"
	"strings"
)

// The kinds of token the text is split into. Space and comments are insignificant; a
// string, a single-quoted string, a number and a word can each be a value or a key.
const (
	kindSpace   = "space"
	kindComment = "comment"
	kindString  = "string"
	kindQuoted  = "quoted"
	kindNumber  = "number"
	kindWord    = "word"
	kindPunct   = "punct"
	kindOther   = "other"
)

// token is one piece of the text: its kind, what it says, and where it starts and how
// long it is, both in characters.
type token struct {
	kind   string
	text   string
	offset int
	length int
}

// is reports whether the token is punctuation saying one of the characters in any.
func (t token) is(any string) bool {
	return t.kind == kindPunct && strings.Contains(any, t.text)
}

// isValueKind reports whether the token is of a kind that can be a value or a key.
func (t token) isValueKind() bool {
	switch t.kind {
	case kindString, kindQuoted, kindNumber, kindWord:
		return true
	}
	return false
}

// tokens splits text into tokens, every character in one. Each kind is tried in turn
// where the last token ended, as the Python's one pattern tries its alternatives: space,
// a comment, a string, a single-quoted string, a number, a word, punctuation, and
// failing all of those a single character.
func tokens(text []rune) []token {
	found := []token{}
	for position := 0; position < len(text); {
		kind, end := tokenAt(text, position)
		found = append(found, token{
			kind: kind, text: string(text[position:end]), offset: position, length: end - position,
		})
		position = end
	}
	return found
}

// tokenAt is the kind of the token that starts at position, and where it ends.
func tokenAt(text []rune, position int) (string, int) {
	char := text[position]
	if isSpace(char) {
		return kindSpace, spaceEnd(text, position)
	}
	if end, ok := commentEnd(text, position); ok {
		return kindComment, end
	}
	if char == '"' || char == '\'' {
		if end, ok := stringEnd(text, position); ok {
			if char == '"' {
				return kindString, end
			}
			return kindQuoted, end
		}
	}
	if end, ok := numberEnd(text, position); ok {
		return kindNumber, end
	}
	if end, ok := wordEnd(text, position); ok {
		return kindWord, end
	}
	if strings.ContainsRune("{}[]:,", char) {
		return kindPunct, position + 1
	}
	return kindOther, position + 1
}

// isSpace reports whether char is white space as Python's \s and str.strip take it:
// Unicode's White_Space and the four separators U+001C to U+001F. Go's own \s is ASCII's
// alone, and unicode.IsSpace leaves those four out.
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

// isBlank reports whether text is nothing but white space, as Python's str.strip finds.
func isBlank(text []rune) bool {
	for _, char := range text {
		if !isSpace(char) {
			return false
		}
	}
	return true
}

func spaceEnd(text []rune, position int) int {
	for position < len(text) && isSpace(text[position]) {
		position++
	}
	return position
}

// commentEnd is where the comment that starts at position ends: a // comment at the end
// of its line, and a /* comment after its first */, without which it is no comment.
func commentEnd(text []rune, position int) (int, bool) {
	if text[position] != '/' || position+1 >= len(text) {
		return 0, false
	}
	switch text[position+1] {
	case '/':
		end := position + 2
		for end < len(text) && text[end] != '\n' {
			end++
		}
		return end, true
	case '*':
		for end := position + 2; end+1 < len(text); end++ {
			if text[end] == '*' && text[end+1] == '/' {
				return end + 2, true
			}
		}
	}
	return 0, false
}

// stringEnd is where the string whose opening quote is at position ends: after the next
// quote of its kind that no backslash escapes. A string ends on its own line, unless a
// backslash escapes the line's end; one that does not end is no string.
func stringEnd(text []rune, position int) (int, bool) {
	quote := text[position]
	for end := position + 1; end < len(text); end++ {
		switch text[end] {
		case quote:
			return end + 1, true
		case '\n':
			return 0, false
		case '\\':
			end++ // the character it escapes, whatever it is
		}
	}
	return 0, false
}

// numberEnd is where the JSON number that starts at position ends. A point or an e with
// no digit after it is not part of the number.
func numberEnd(text []rune, position int) (int, bool) {
	end := position
	if text[end] == '-' {
		end++
	}
	switch {
	case end < len(text) && text[end] == '0':
		end++
	case end < len(text) && text[end] >= '1' && text[end] <= '9':
		end = digitsEnd(text, end)
	default:
		return 0, false
	}
	if end+1 < len(text) && text[end] == '.' && isDigit(text[end+1]) {
		end = digitsEnd(text, end+1)
	}
	if end < len(text) && (text[end] == 'e' || text[end] == 'E') {
		exponent := end + 1
		if exponent < len(text) && (text[exponent] == '+' || text[exponent] == '-') {
			exponent++
		}
		if exponent < len(text) && isDigit(text[exponent]) {
			end = digitsEnd(text, exponent)
		}
	}
	return end, true
}

func digitsEnd(text []rune, position int) int {
	for position < len(text) && isDigit(text[position]) {
		position++
	}
	return position
}

// wordEnd is where the bare word that starts at position ends: a letter, _ or $, then
// any of those and digits, with a minus sign before it or none.
func wordEnd(text []rune, position int) (int, bool) {
	end := position
	if text[end] == '-' {
		end++
	}
	if end >= len(text) || !isWordStart(text[end]) {
		return 0, false
	}
	for end < len(text) && (isWordStart(text[end]) || isDigit(text[end])) {
		end++
	}
	return end, true
}

func isWordStart(char rune) bool {
	return (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || char == '_' || char == '$'
}

// lines turns offsets in a text into lines and columns, both counted from 1.
type lines struct {
	starts []int
}

func newLines(text []rune) lines {
	starts := []int{0}
	for offset, char := range text {
		if char == '\n' {
			starts = append(starts, offset+1)
		}
	}
	return lines{starts: starts}
}

// at is the line and column of the character at offset.
func (l lines) at(offset int) (int, int) {
	line := sort.SearchInts(l.starts, offset+1) // how many lines start at or before it
	return line, offset - l.starts[line-1] + 1
}
