package logicapps

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text as Python's str works on it, where Go's strings package would differ: what counts
// as white space, upper and lower case past the one-to-one, and places counted in
// characters.

// isSpace reports whether a character is white space to Python's str.isspace, strip and
// split: the usual ones, the information separators U+001C to U+001F, and Unicode's
// spaces.
func isSpace(char rune) bool {
	switch {
	case char >= 0x09 && char <= 0x0d, char >= 0x1c && char <= 0x20, char == 0x85, char == 0xa0,
		char == 0x1680, char >= 0x2000 && char <= 0x200a, char == 0x2028, char == 0x2029,
		char == 0x202f, char == 0x205f, char == 0x3000:
		return true
	}
	return false
}

// strip is text.strip(): text without the white space at its ends.
func strip(text string) string {
	return strings.TrimFunc(text, isSpace)
}

// splitSpaces is text.split(): its words, split on runs of white space.
func splitSpaces(text string) []string {
	return strings.FieldsFunc(text, isSpace)
}

// runeCount is len(text): how many characters it has.
func runeCount(text string) int { return utf8.RuneCountInString(text) }

// characterAt is a byte offset in text as a place counted in characters; -1 stays -1.
func characterAt(text string, offset int) int {
	if offset < 0 {
		return -1
	}
	return utf8.RuneCountInString(text[:offset])
}

// decimalDigit is the value of a decimal digit in any script, and whether char is one:
// what Python's int() and float() take for a digit. Unicode lays every script's digits
// out as a run from zero to nine.
func decimalDigit(char rune) (int, bool) {
	if char >= '0' && char <= '9' {
		return int(char - '0'), true
	}
	if char < 0x80 || !unicode.IsDigit(char) {
		return 0, false
	}
	for _, span := range unicode.Nd.R16 {
		if rune(span.Lo) <= char && char <= rune(span.Hi) {
			return int(char-rune(span.Lo)) % 10, true
		}
	}
	for _, span := range unicode.Nd.R32 {
		if rune(span.Lo) <= char && char <= rune(span.Hi) {
			return int(char-rune(span.Lo)) % 10, true
		}
	}
	return 0, false
}

// lower is text.lower(). Python lowers by Unicode's full mappings: a capital I with a dot
// becomes an i and a combining dot, and a capital sigma ending a word becomes the final
// sigma.
func lower(text string) string {
	characters := []rune(text)
	var out strings.Builder
	for index, char := range characters {
		switch char {
		case 0x130:
			out.WriteString("i\u0307")
		case 0x3a3:
			if endsWord(characters, index) {
				out.WriteRune(0x3c2)
			} else {
				out.WriteRune(0x3c3)
			}
		default:
			out.WriteRune(unicode.ToLower(char))
		}
	}
	return out.String()
}

// endsWord reports whether the capital sigma at index ends a word: a cased letter comes
// before it and none after, letting characters that case ignores stand between.
func endsWord(characters []rune, index int) bool {
	before := index - 1
	for before >= 0 && caseIgnorable(characters[before]) {
		before--
	}
	if before < 0 || !cased(characters[before]) {
		return false
	}
	after := index + 1
	for after < len(characters) && caseIgnorable(characters[after]) {
		after++
	}
	return after == len(characters) || !cased(characters[after])
}

// cased reports whether a character has a case, as Unicode's Cased property says.
func cased(char rune) bool {
	return unicode.In(char, unicode.Lu, unicode.Ll, unicode.Lt, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

// midWord is the punctuation Unicode lets stand inside a word (its Word_Break values
// MidLetter, MidNumLet and Single_Quote), which case ignores.
const midWord = "'.:\u00b7\u0387\u055f\u05f4\u2018\u2019\u2024\u2027\ufe13\ufe52\ufe55\uff07\uff0e\uff1a"

// caseIgnorable reports whether case ignores a character, as Unicode's Case_Ignorable
// property says: marks, formats, modifier letters and symbols, and punctuation inside a
// word.
func caseIgnorable(char rune) bool {
	return unicode.In(char, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk) || strings.ContainsRune(midWord, char)
}

// upper is text.upper(). Python raises by Unicode's full mappings, where one character
// can become several: a sharp s becomes SS.
func upper(text string) string {
	var out strings.Builder
	for _, char := range text {
		if several, ok := upperSeveral[char]; ok {
			out.WriteString(several)
			continue
		}
		out.WriteRune(unicode.ToUpper(char))
	}
	return out.String()
}

// upperSeveral is each character whose upper case is more than one character, from
// Python's own tables.
var upperSeveral = map[rune]string{
	0x00df: "\u0053\u0053", 0x0149: "\u02bc\u004e", 0x01f0: "\u004a\u030c",
	0x0390: "\u0399\u0308\u0301", 0x03b0: "\u03a5\u0308\u0301", 0x0587: "\u0535\u0552",
	0x1e96: "\u0048\u0331", 0x1e97: "\u0054\u0308", 0x1e98: "\u0057\u030a", 0x1e99: "\u0059\u030a",
	0x1e9a: "\u0041\u02be", 0x1f50: "\u03a5\u0313", 0x1f52: "\u03a5\u0313\u0300",
	0x1f54: "\u03a5\u0313\u0301", 0x1f56: "\u03a5\u0313\u0342", 0x1f80: "\u1f08\u0399",
	0x1f81: "\u1f09\u0399", 0x1f82: "\u1f0a\u0399", 0x1f83: "\u1f0b\u0399", 0x1f84: "\u1f0c\u0399",
	0x1f85: "\u1f0d\u0399", 0x1f86: "\u1f0e\u0399", 0x1f87: "\u1f0f\u0399", 0x1f88: "\u1f08\u0399",
	0x1f89: "\u1f09\u0399", 0x1f8a: "\u1f0a\u0399", 0x1f8b: "\u1f0b\u0399", 0x1f8c: "\u1f0c\u0399",
	0x1f8d: "\u1f0d\u0399", 0x1f8e: "\u1f0e\u0399", 0x1f8f: "\u1f0f\u0399", 0x1f90: "\u1f28\u0399",
	0x1f91: "\u1f29\u0399", 0x1f92: "\u1f2a\u0399", 0x1f93: "\u1f2b\u0399", 0x1f94: "\u1f2c\u0399",
	0x1f95: "\u1f2d\u0399", 0x1f96: "\u1f2e\u0399", 0x1f97: "\u1f2f\u0399", 0x1f98: "\u1f28\u0399",
	0x1f99: "\u1f29\u0399", 0x1f9a: "\u1f2a\u0399", 0x1f9b: "\u1f2b\u0399", 0x1f9c: "\u1f2c\u0399",
	0x1f9d: "\u1f2d\u0399", 0x1f9e: "\u1f2e\u0399", 0x1f9f: "\u1f2f\u0399", 0x1fa0: "\u1f68\u0399",
	0x1fa1: "\u1f69\u0399", 0x1fa2: "\u1f6a\u0399", 0x1fa3: "\u1f6b\u0399", 0x1fa4: "\u1f6c\u0399",
	0x1fa5: "\u1f6d\u0399", 0x1fa6: "\u1f6e\u0399", 0x1fa7: "\u1f6f\u0399", 0x1fa8: "\u1f68\u0399",
	0x1fa9: "\u1f69\u0399", 0x1faa: "\u1f6a\u0399", 0x1fab: "\u1f6b\u0399", 0x1fac: "\u1f6c\u0399",
	0x1fad: "\u1f6d\u0399", 0x1fae: "\u1f6e\u0399", 0x1faf: "\u1f6f\u0399", 0x1fb2: "\u1fba\u0399",
	0x1fb3: "\u0391\u0399", 0x1fb4: "\u0386\u0399", 0x1fb6: "\u0391\u0342",
	0x1fb7: "\u0391\u0342\u0399", 0x1fbc: "\u0391\u0399", 0x1fc2: "\u1fca\u0399",
	0x1fc3: "\u0397\u0399", 0x1fc4: "\u0389\u0399", 0x1fc6: "\u0397\u0342",
	0x1fc7: "\u0397\u0342\u0399", 0x1fcc: "\u0397\u0399", 0x1fd2: "\u0399\u0308\u0300",
	0x1fd3: "\u0399\u0308\u0301", 0x1fd6: "\u0399\u0342", 0x1fd7: "\u0399\u0308\u0342",
	0x1fe2: "\u03a5\u0308\u0300", 0x1fe3: "\u03a5\u0308\u0301", 0x1fe4: "\u03a1\u0313",
	0x1fe6: "\u03a5\u0342", 0x1fe7: "\u03a5\u0308\u0342", 0x1ff2: "\u1ffa\u0399",
	0x1ff3: "\u03a9\u0399", 0x1ff4: "\u038f\u0399", 0x1ff6: "\u03a9\u0342",
	0x1ff7: "\u03a9\u0342\u0399", 0x1ffc: "\u03a9\u0399", 0xfb00: "\u0046\u0046",
	0xfb01: "\u0046\u0049", 0xfb02: "\u0046\u004c", 0xfb03: "\u0046\u0046\u0049",
	0xfb04: "\u0046\u0046\u004c", 0xfb05: "\u0053\u0054", 0xfb06: "\u0053\u0054",
	0xfb13: "\u0544\u0546", 0xfb14: "\u0544\u0535", 0xfb15: "\u0544\u053b", 0xfb16: "\u054e\u0546",
	0xfb17: "\u0544\u053d",
}
