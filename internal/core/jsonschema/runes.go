package jsonschema

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// lastRune is the last character there is.
const lastRune = unicode.MaxRune

// span is the characters from low to high, both among them.
type span struct {
	low  rune
	high rune
}

// runes is a set of characters, as a character class holds one.
type runes []span

// The classes Python's re.ASCII gives \d, \s and \w: \s has the vertical tab that Go's
// \s has not.
var (
	digitRunes = runes{{'0', '9'}}
	spaceRunes = runes{{'\t', '\r'}, {' ', ' '}}
	wordRunes  = runes{{'0', '9'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}}
	allRunes   = runes{{0, lastRune}}
)

// tidy is the set with its spans in order, and those that touch or overlap made one.
func (r runes) tidy() runes {
	if len(r) == 0 {
		return runes{}
	}
	sorted := append(runes{}, r...)
	sort.Slice(sorted, func(first, second int) bool { return sorted[first].low < sorted[second].low })
	tidied := runes{sorted[0]}
	for _, next := range sorted[1:] {
		last := &tidied[len(tidied)-1]
		if next.low <= last.high+1 {
			last.high = max(last.high, next.high)
			continue
		}
		tidied = append(tidied, next)
	}
	return tidied
}

// without is every character that is not in the set.
func (r runes) without() runes {
	rest := runes{}
	next := rune(0)
	for _, held := range r.tidy() {
		if held.low > next {
			rest = append(rest, span{next, held.low - 1})
		}
		next = held.high + 1
	}
	if next <= lastRune {
		rest = append(rest, span{next, lastRune})
	}
	return rest
}

// has reports whether char is in the set.
func (r runes) has(char rune) bool {
	for _, held := range r {
		if char >= held.low && char <= held.high {
			return true
		}
	}
	return false
}

// caseless is the set as Python's re.ASCII reads it when case is ignored: with A to Z
// and a to z each in it when the other is, and no other letter changed.
func (r runes) caseless() runes {
	both := append(runes{}, r...)
	for lower := 'a'; lower <= 'z'; lower++ {
		upper := lower - 'a' + 'A'
		if r.has(lower) || r.has(upper) {
			both = append(both, span{lower, lower}, span{upper, upper})
		}
	}
	return both
}

// class is the set as Go's regexp writes a character class, every character by its
// number, so that none means anything else to it.
func (r runes) class() string {
	tidied := r.tidy()
	if len(tidied) == 0 {
		return `[^\x{0}-\x{10ffff}]` // a class no character is in
	}
	var text strings.Builder
	text.WriteByte('[')
	for _, held := range tidied {
		text.WriteString(runeText(held.low))
		if held.high > held.low {
			text.WriteString("-" + runeText(held.high))
		}
	}
	text.WriteByte(']')
	return text.String()
}

// runeText is a character by its number, as Go's regexp reads one.
func runeText(char rune) string {
	return `\x{` + strconv.FormatInt(int64(char), 16) + `}`
}

// Categories ------------------------------------------------------------------------------

// categories is the text categoryRanges has made, by category: \p{L} is some seven hundred
// ranges, and a schema may use it many times.
var categories sync.Map

// categoryRanges is the characters of a Unicode general category (L, or Lu), as the inside
// of a class in Python's own writing, and whether there is such a category. The characters
// are those of Go's version of Unicode.
func categoryRanges(name string) (string, bool) {
	if made, known := categories.Load(name); known {
		return made.(string), true
	}
	table := unicode.Categories[name]
	if table == nil || name == "LC" { // the letters with case, which Python has no name for
		return "", false
	}
	members := runes{}
	for _, held := range table.R16 {
		members = append(members, stepped(rune(held.Lo), rune(held.Hi), rune(held.Stride))...)
	}
	for _, held := range table.R32 {
		members = append(members, stepped(rune(held.Lo), rune(held.Hi), rune(held.Stride))...)
	}
	var text strings.Builder
	for _, held := range members.tidy() {
		fmt.Fprintf(&text, `\U%08x`, held.low)
		if held.high > held.low {
			fmt.Fprintf(&text, `-\U%08x`, held.high)
		}
	}
	categories.Store(name, text.String())
	return text.String(), true
}

// stepped is every stride-th character from low to high.
func stepped(low, high, stride rune) runes {
	if stride == 1 {
		return runes{{low, high}}
	}
	found := runes{}
	for char := low; char <= high; char += stride {
		found = append(found, span{char, char})
	}
	return found
}

// Group names -----------------------------------------------------------------------------

// The few characters Unicode lets start or go on a name (ID_Start, ID_Continue) but not
// once a name is normalised (XID_Start, XID_Continue), which is what Python asks.
var (
	notXIDStart = runes{
		{0x037a, 0x037a}, {0x0e33, 0x0e33}, {0x0eb3, 0x0eb3}, {0x309b, 0x309c}, {0xfc5e, 0xfc63},
		{0xfdfa, 0xfdfb}, {0xfe70, 0xfe70}, {0xfe72, 0xfe72}, {0xfe74, 0xfe74}, {0xfe76, 0xfe76},
		{0xfe78, 0xfe78}, {0xfe7a, 0xfe7a}, {0xfe7c, 0xfe7c}, {0xfe7e, 0xfe7e}, {0xff9e, 0xff9f},
	}
	notXIDContinue = runes{
		{0x037a, 0x037a}, {0x309b, 0x309c}, {0xfc5e, 0xfc63}, {0xfdfa, 0xfdfb}, {0xfe70, 0xfe70},
		{0xfe72, 0xfe72}, {0xfe74, 0xfe74}, {0xfe76, 0xfe76}, {0xfe78, 0xfe78}, {0xfe7a, 0xfe7a},
		{0xfe7c, 0xfe7c}, {0xfe7e, 0xfe7e},
	}
)

// isIdentifier reports whether name is one a group may have: what Python's
// str.isidentifier takes, by Go's tables of Unicode.
func isIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for index, char := range name {
		if index == 0 && !startsName(char) || index > 0 && !continuesName(char) {
			return false
		}
	}
	return true
}

func startsName(char rune) bool {
	if char < unicode.MaxASCII {
		return char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
	}
	return idStart(char) && !notXIDStart.has(char)
}

func continuesName(char rune) bool {
	if char < unicode.MaxASCII {
		return startsName(char) || char >= '0' && char <= '9'
	}
	if notXIDContinue.has(char) {
		return false
	}
	return idStart(char) || unicode.In(char, unicode.Mn, unicode.Mc, unicode.Nd, unicode.Pc, unicode.Other_ID_Continue) &&
		!unicode.In(char, unicode.Pattern_Syntax, unicode.Pattern_White_Space)
}

func idStart(char rune) bool {
	return unicode.In(char, unicode.L, unicode.Nl, unicode.Other_ID_Start) &&
		!unicode.In(char, unicode.Pattern_Syntax, unicode.Pattern_White_Space)
}
