package jsonschema

import (
	"regexp"
	"strconv"
	"strings"
)

// Patterns --------------------------------------------------------------------------------
//
// The Python ldo reads a pattern with Python's re: it first makes ECMA 262's "$" and
// "(?<name>" Python's (pythonPattern), then compiles the result with re.ASCII and searches
// with it. Go's regexp reads another dialect, and several things alike in writing differ
// in meaning (\s, {,3}, [[:alpha:]], \p{L}, a count over 1000, ^* ...). So a pattern is not
// handed to regexp as written: it is read here as Python 3.13's re reads it (parse.go, a
// port of its parser), and written again as an expression Go's regexp matches alike
// (the rest of this file, and runes.go). A pattern the Python refuses is refused here.
//
// All that is asked of a pattern is whether it matches somewhere in a text, so what only
// changes which match is found (a lazy *?, a group's name or number) is dropped.
//
// What Python's re takes and Go's regexp cannot do is refused too, with the Python's own
// message for a pattern it cannot read:
//
//   - looking ahead or behind: (?=...), (?!...), (?<=...), (?<!...)
//   - going back to a group: \1, (?P=name), (?(1)yes|no)
//   - possessive repeats and atomic groups: a*+, a++, a?+, a{2}+, (?>...)
//   - a character by its name: \N{BULLET}
//   - Unicode's classes for part of a pattern: (?u:...)
//   - a $ that the Python's own reading left as Python's, which it does after a "[" in a
//     comment, unless (?m) is on: (?#[)$
//   - repeats that multiply out to more than a million characters, in one repeat or in
//     the whole pattern: a{1000001}, or (?:a{2000}){2000}
//   - groups more than three hundred deep, one inside another
//
// Where the Python does not refuse a pattern but fails on it (an OverflowError for
// a{4294967295}, a ValueError for (?u) or a count of more than 4300 digits, a
// RecursionError for some five hundred groups one inside another), it is refused here.

// pattern is a pattern as read: Go's expression for what the Python's matches.
type pattern struct {
	any *regexp.Regexp
	// empty is the expression for the empty text, when it is another: Python 3.13's \B
	// never matches in a text with nothing in it (3.14's does, as Go's and ECMA 262's do).
	empty *regexp.Regexp
}

// search reports whether the pattern matches somewhere in text.
func (p *pattern) search(text string) bool {
	if text == "" && p.empty != nil {
		return p.empty.MatchString(text)
	}
	return p.any.MatchString(text)
}

// readPattern is a JSON Schema pattern read as the Python reads it, and whether it can be
// read at all.
func readPattern(written string) (*pattern, bool) {
	python := pythonPattern(written)
	expression, nonBoundary, readable := translate(python, false)
	if !readable {
		return nil, false
	}
	compiled, err := regexp.Compile(expression)
	if err != nil { // more than Go's regexp holds: mostCost and maxNesting should keep any from here
		return nil, false
	}
	read := &pattern{any: compiled}
	if nonBoundary {
		expression, _, _ = translate(python, true)
		if read.empty, err = regexp.Compile(expression); err != nil {
			return nil, false
		}
	}
	return read, true
}

// pythonPattern is an ECMA 262 pattern as Python reads it alike: "$" the end of the text
// (Python's also matches before a final line break), and "(?<name>" a named group.
func pythonPattern(written string) []rune {
	pattern := []rune(written)
	python := make([]rune, 0, len(pattern)+8)
	at, inClass := 0, false
	for at < len(pattern) {
		char := pattern[at]
		if char == '\\' && at+1 < len(pattern) {
			python = append(python, pattern[at], pattern[at+1])
			at += 2
			continue
		}
		switch {
		case inClass:
			inClass = char != ']'
		case char == '[':
			inClass = true
		case char == '$':
			python = append(python, '\\', 'Z')
			at++
			continue
		case startsGroupName(pattern, at):
			python = append(python, '(', '?', 'P', '<')
			at += 3
			continue
		}
		python = append(python, char)
		at++
	}
	return python
}

// startsGroupName reports whether "(?<" is at at, with no "=" or "!" after it (which
// would look behind).
func startsGroupName(pattern []rune, at int) bool {
	if at+3 > len(pattern) || pattern[at] != '(' || pattern[at+1] != '?' || pattern[at+2] != '<' {
		return false
	}
	return at+3 == len(pattern) || (pattern[at+3] != '=' && pattern[at+3] != '!')
}

// Go's regexp takes a count of 1000 at most, the counts of repeats inside one another
// multiplied together.
const mostCopies = 1000

// mostCost is how much matching a pattern may multiply out to: about how many characters
// its repeats, written out in full, would match. Go's regexp compiles a repeat by writing
// it out, so past this a pattern costs seconds and hundreds of megabytes to read.
const mostCost = 1_000_000

// What a piece of a pattern is, for what may follow it: Python refuses to repeat an
// assertion (^*, \b+) or a repeat (a**).
const (
	plainPiece = iota
	assertionPiece
	repeatPiece
)

// piece is one item of a pattern, written for Go's regexp.
type piece struct {
	text string
	kind int
	// whole is whether text is one item to Go too, which a repeat can follow as it is.
	whole bool
	// copies is the most copies Go counts of anything inside it: each of its repeats'
	// counts multiplied by those of the repeats it is inside.
	copies int
	// cost is about how many characters the piece, its repeats written out, matches.
	cost int
}

// grouped is the piece as one item: itself, or in a group.
func (p piece) grouped() string {
	if p.whole {
		return p.text
	}
	return "(?:" + p.text + ")"
}

// repeated is item taken least to most times (most below 0 is any number), and whether
// it is small enough to write.
func repeated(item piece, least, most int) (piece, bool) {
	if most == 0 {
		return piece{text: "(?:)", kind: repeatPiece, whole: true, copies: 1, cost: 1}, true
	}
	longest := most
	if most < 0 {
		longest = least + 1
	}
	cost := int64(item.cost) * int64(longest)
	if cost > mostCost {
		return piece{}, false
	}
	found := piece{kind: repeatPiece, copies: item.copies, cost: int(cost)}
	unit := item.grouped()
	switch {
	case least == 1 && most == 1:
		found.text, found.whole = item.text, item.whole
	case least == 0 && most == 1:
		found.text = unit + "?"
	case least == 0 && most < 0:
		found.text = unit + "*"
	case least == 1 && most < 0:
		found.text = unit + "+"
	default:
		found.text, found.copies = counted(unit, item.copies, least, most)
	}
	return found, true
}

// counted is unit taken least to most times, written with counts Go's regexp takes: one
// count when it is small enough, else several one after another, which match the same.
// With it, the most copies Go then counts inside it.
func counted(unit string, copies, least, most int) (string, int) {
	room := mostCopies / copies
	if longest := max(least, most); longest <= room {
		switch {
		case most < 0:
			return unit + "{" + strconv.Itoa(least) + ",}", copies * longest
		case least == most:
			return unit + "{" + strconv.Itoa(least) + "}", copies * longest
		}
		return unit + "{" + strconv.Itoa(least) + "," + strconv.Itoa(most) + "}", copies * longest
	}
	text := strings.Repeat(times(unit, room), least/room) + times(unit, least%room)
	if most < 0 {
		return text + unit + "*", copies * room
	}
	return text + upTo(unit, most-least, room), copies * room
}

// times is unit taken count times, where count is one Go's regexp takes.
func times(unit string, count int) string {
	switch count {
	case 0:
		return ""
	case 1:
		return unit
	}
	return unit + "{" + strconv.Itoa(count) + "}"
}

// upTo is unit taken up to total times, room at a time: whole runs of room, each taken or
// left out, and then up to one fewer than room. Every count up to total is made so, and in
// few ways. One "up to room" after another would make each count in thousands of ways,
// and Go's regexp follows every one of them at every character of a text: seconds for a
// text of ten thousand characters and ^.{0,65535}$.
func upTo(unit string, total, room int) string {
	if total <= room {
		return atMost(unit, total)
	}
	last := room - 1
	runs := total - last
	text := strings.Repeat("(?:"+times(unit, room)+")?", runs/room)
	if odd := runs % room; odd > 0 {
		text += "(?:" + times(unit, odd) + ")?"
	}
	return text + atMost(unit, last)
}

// atMost is unit taken up to count times, where count is one Go's regexp takes.
func atMost(unit string, count int) string {
	switch count {
	case 0:
		return ""
	case 1:
		return unit + "?"
	}
	return unit + "{0," + strconv.Itoa(count) + "}"
}
