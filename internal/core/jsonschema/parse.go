package jsonschema

import (
	"strconv"
	"strings"
)

// This file reads a pattern as Python 3.13's re reads one (its re/_parser.py, function for
// function: _parse_sub is alternation, _parse is sequence, _escape and _class_escape are
// escape and classEscape, _parse_flags is inlineFlags), and writes each piece it reads for
// Go's regexp. Python's parser refuses with a message for each thing wrong; here every
// one of them is the same refusal, so a function gives false for "not read".

// Python's flags, as a pattern writes them inline: (?i), (?s:...), (?i-m:...).
const (
	ignoreCase = 1 << iota
	localeFlag
	multiLine
	dotAll
	verboseFlag
	asciiFlag
	unicodeFlag
)

const typeFlags = asciiFlag | localeFlag | unicodeFlag

var flagLetters = map[string]int{
	"i": ignoreCase, "L": localeFlag, "m": multiLine, "s": dotAll, "x": verboseFlag,
	"a": asciiFlag, "u": unicodeFlag,
}

const (
	specialChars = `.\[{()*+?^$|`
	octalDigits  = "01234567"
	digitChars   = "0123456789"
	hexDigits    = "0123456789abcdefABCDEF"
	whitespace   = " \t\n\r\v\f"
	// maxRepeat is Python's MAXREPEAT: a count of this or more is an OverflowError there.
	maxRepeat = 4294967295
	// maxDigits is the longest run of digits Python's int reads.
	maxDigits = 4300
	// maxNesting is how deep groups may nest. Go's regexp takes an expression a thousand
	// levels high, and a group can add three (a choice, a sequence and a repeat), so
	// this is what it always takes. Python fails (a RecursionError) at some five hundred.
	maxNesting = 300
)

// tokens is a pattern as the parser takes it: a character at a time, a backslash and the
// character after it as one. It is Python's Tokenizer.
type tokens struct {
	text  []rune
	index int
	// next is the token to come, and more whether there is one.
	next string
	more bool
}

// newTokens is the tokens of text, and false when a backslash ends it with nothing to
// escape, which Python refuses when it gets there (and it always does, or refuses sooner).
func newTokens(text []rune) (*tokens, bool) {
	for at := 0; at < len(text); at++ {
		if text[at] == '\\' {
			if at+1 == len(text) {
				return nil, false
			}
			at++
		}
	}
	source := &tokens{text: text}
	source.advance()
	return source, true
}

func (t *tokens) advance() {
	if t.index >= len(t.text) {
		t.next, t.more = "", false
		return
	}
	width := 1
	if t.text[t.index] == '\\' {
		width = 2
	}
	t.next, t.more = string(t.text[t.index:t.index+width]), true
	t.index += width
}

// match takes the next token when it is char.
func (t *tokens) match(char string) bool {
	if t.more && t.next == char {
		t.advance()
		return true
	}
	return false
}

// get takes the next token: false at the end.
func (t *tokens) get() (string, bool) {
	this, more := t.next, t.more
	t.advance()
	return this, more
}

// nextIn reports whether the next token is one of the characters of set.
func (t *tokens) nextIn(set string) bool {
	return t.more && len(t.next) == 1 && strings.Contains(set, t.next)
}

// getWhile takes up to count tokens that are characters of set.
func (t *tokens) getWhile(count int, set string) string {
	found := ""
	for range count {
		if !t.nextIn(set) {
			break
		}
		found += t.next
		t.advance()
	}
	return found
}

// getUntil takes the tokens up to terminator, and that too: false when there are none
// before it, or it never comes.
func (t *tokens) getUntil(terminator string) (string, bool) {
	found := ""
	for {
		this, more := t.get()
		if !more {
			return "", false
		}
		if this == terminator {
			return found, found != ""
		}
		found += this
	}
}

// tell is where the next token starts.
func (t *tokens) tell() int {
	return t.index - len([]rune(t.next))
}

func (t *tokens) seek(index int) {
	t.index = index
	t.advance()
}

// reading is one pattern being read.
type reading struct {
	source *tokens
	// flags is the flags of the whole pattern: re.ASCII, and what a (?i) at its start adds.
	flags int
	names map[string]bool
	// emptyText is whether this is the expression for the empty text, and nonBoundary
	// whether the pattern has a \B, which is all the two differ by.
	emptyText   bool
	nonBoundary bool
	// looks is the looks ahead and behind read so far, of the pattern or of the look now
	// being read.
	looks []*look
}

// translate is a pattern, as Python reads it, compiled to match alike; whether it has a
// \B; and whether it could be read.
func translate(python []rune, emptyText bool) (found matcher, nonBoundary, readable bool) {
	source, whole := newTokens(python)
	if !whole {
		return nil, false, false
	}
	read := &reading{source: source, flags: asciiFlag, names: map[string]bool{}, emptyText: emptyText}
	all, readable := read.alternation(false, 0, asciiFlag)
	if !readable || source.more { // a ")" with no "(" before it stops the reading early
		return nil, false, false
	}
	if all.cost > mostCost {
		return nil, false, false
	}
	if found, readable = compiled(all.text, read.looks); !readable {
		return nil, false, false
	}
	return found, read.nonBoundary, true
}

// alternation reads a|b|c, to the end of the pattern or of its group.
func (r *reading) alternation(verbose bool, nested, flags int) (piece, bool) {
	if nested > maxNesting {
		return piece{}, false
	}
	branches := []string{}
	found := piece{copies: 1}
	for {
		if nested == 0 {
			flags = r.flags
		}
		branch, readable := r.sequence(verbose, nested, nested == 0 && len(branches) == 0, flags)
		if !readable {
			return piece{}, false
		}
		if len(branches) == 0 {
			found.width = branch.width
		}
		found.width = found.width.or(branch.width)
		branches = append(branches, branch.text)
		found.copies = max(found.copies, branch.copies)
		found.cost = min(found.cost+branch.cost, mostCost+1)
		if !r.source.match("|") {
			break
		}
		if nested == 0 {
			verbose = r.flags&verboseFlag != 0
		}
	}
	found.text = strings.Join(branches, "|")
	return found, true
}

// sequence reads one item after another, up to a "|" or a ")" or the end.
func (r *reading) sequence(verbose bool, nested int, first bool, flags int) (piece, bool) {
	items := []piece{}
	for r.source.more && r.source.next != "|" && r.source.next != ")" {
		this, _ := r.source.get()
		if verbose && r.skipped(this) {
			continue
		}
		var item piece
		readable := true
		switch {
		case this[0] == '\\':
			item, readable = r.escape(this, flags)
		case !strings.Contains(specialChars, this):
			item = literal([]rune(this)[0], flags)
		case this == "[":
			item, readable = r.class(flags)
		case strings.Contains("*+?{", this):
			least, most, counts, readable := r.repeat(this)
			if !readable {
				return piece{}, false
			}
			if !counts { // a "{" that starts no count is itself
				items = append(items, literal('{', flags))
				continue
			}
			if len(items) == 0 || items[len(items)-1].kind != plainPiece {
				return piece{}, false // nothing to repeat, or a repeat of a repeat
			}
			// A "?" makes the repeat lazy: it matches the same texts, and which part of
			// one is not asked. A "+" makes it possessive, which Go's regexp cannot do.
			if lazy := r.source.match("?"); !lazy && r.source.match("+") {
				return piece{}, false
			}
			if items[len(items)-1], readable = repeated(items[len(items)-1], least, most); !readable {
				return piece{}, false
			}
			continue
		case this == ".":
			item = anyChar(flags)
		case this == "(":
			group, kept, readable := r.group(verbose, nested, first && len(items) == 0, flags)
			if !readable {
				return piece{}, false
			}
			if !kept { // a comment, or flags for the whole pattern
				flags, verbose = r.groupFlags(first, flags, verbose)
				continue
			}
			item = group
		case this == "^":
			item = assertion(`\A`)
			if flags&multiLine != 0 {
				item = assertion(`(?m:^)`)
			}
		default: // "$", which only a comment's wake leaves for Python to read as its own
			if flags&multiLine == 0 {
				return piece{}, false // the end, or before a last line break: Go has no such
			}
			item = assertion(`(?m:$)`)
		}
		if !readable {
			return piece{}, false
		}
		items = append(items, item)
	}
	return joined(items), true
}

// groupFlags is the flags and verbosity to read on with after a group that left no item:
// those of the whole pattern when this is its start, where alone they can change.
func (r *reading) groupFlags(first bool, flags int, verbose bool) (int, bool) {
	if !first {
		return flags, verbose
	}
	return r.flags, r.flags&verboseFlag != 0
}

// skipped reports whether this is white space or a comment, which a verbose pattern
// passes over, and takes the rest of the comment.
func (r *reading) skipped(this string) bool {
	if len(this) == 1 && strings.Contains(whitespace, this) {
		return true
	}
	if this != "#" {
		return false
	}
	for {
		if next, more := r.source.get(); !more || next == "\n" {
			return true
		}
	}
}

// joined is items one after another, as one piece.
func joined(items []piece) piece {
	if len(items) == 1 {
		return items[0]
	}
	found := piece{copies: 1}
	var text strings.Builder
	for _, item := range items {
		text.WriteString(item.text)
		found.copies = max(found.copies, item.copies)
		found.cost = min(found.cost+item.cost, mostCost+1)
		found.width = found.width.then(item.width)
	}
	found.text = text.String()
	return found
}

// literal is one character, in either case when case is ignored and it is A to Z.
func literal(char rune, flags int) piece {
	if flags&ignoreCase != 0 {
		if both := (runes{{char, char}}).caseless(); len(both) > 1 {
			return set(both)
		}
	}
	return piece{text: runeText(char), whole: true, copies: 1, cost: 1, width: one}
}

// set is the piece for any character of a set.
func set(found runes) piece {
	return piece{text: found.class(), whole: true, copies: 1, cost: 1, width: one}
}

// anyChar is ".": any character, but a line feed unless the s flag is on.
func anyChar(flags int) piece {
	if flags&dotAll != 0 {
		return set(allRunes)
	}
	return set(runes{{'\n', '\n'}}.without())
}

func assertion(text string) piece {
	return piece{text: text, kind: assertionPiece, whole: true, copies: 1, cost: 1}
}

// repeat reads the count a repeat character starts: the least and the most (below 0 for
// any number), and whether it is a count at all, which a "{" need not start.
func (r *reading) repeat(this string) (least, most int, counts, readable bool) {
	switch this {
	case "?":
		return 0, 1, true, true
	case "*":
		return 0, -1, true, true
	case "+":
		return 1, -1, true, true
	}
	if r.source.more && r.source.next == "}" {
		return 0, 0, false, true
	}
	here := r.source.tell()
	low, high := "", ""
	for r.source.nextIn(digitChars) {
		low += r.source.next
		r.source.advance()
	}
	if r.source.match(",") {
		for r.source.nextIn(digitChars) {
			high += r.source.next
			r.source.advance()
		}
	} else {
		high = low
	}
	if !r.source.match("}") {
		r.source.seek(here)
		return 0, 0, false, true
	}
	least, most = 0, -1
	if low != "" {
		if least, readable = repeatCount(low); !readable {
			return 0, 0, false, false
		}
	}
	if high != "" {
		if most, readable = repeatCount(high); !readable || most < least {
			return 0, 0, false, false
		}
	}
	return least, most, true, true
}

// repeatCount is a count as Python reads it, and false for one it fails on.
func repeatCount(digits string) (int, bool) {
	if len(digits) > maxDigits {
		return 0, false
	}
	// Atoi gives an int, so nothing narrows it: where int is 32 bits, a count past its
	// range is refused rather than wrapped.
	count, err := strconv.Atoi(digits)
	if err != nil || int64(count) >= maxRepeat {
		return 0, false
	}
	return count, true
}

// group reads what follows a "(": the group as a piece, or with kept false nothing (a
// comment, or flags for the whole pattern).
func (r *reading) group(verbose bool, nested int, first bool, flags int) (found piece, kept, readable bool) {
	add, remove := 0, 0
	if r.source.match("?") {
		char, more := r.source.get()
		if !more {
			return piece{}, false, false
		}
		switch {
		case char == "P":
			// A named group. (?P=name) goes back to one, which Go's regexp cannot do, and
			// anything else after the P is not Python's either.
			if !r.source.match("<") {
				return piece{}, false, false
			}
			name, named := r.source.getUntil(">")
			if !named || !isIdentifier(name) || r.names[name] {
				return piece{}, false, false
			}
			r.names[name] = true
		case char == ":":
		case char == "#":
			for {
				if next, more := r.source.get(); !more {
					return piece{}, false, false
				} else if next == ")" {
					return piece{}, false, true
				}
			}
		case char == "=" || char == "!" || char == "<":
			found, readable = r.look(char, verbose, nested, flags)
			return found, readable, readable
		case char == "(" || char == ">":
			// A group that depends on another, and an atomic group, which Go's regexp
			// cannot do.
			return piece{}, false, false
		case flagLetters[char] != 0 || char == "-":
			var whole bool
			if add, remove, whole, readable = r.inlineFlags(char); !readable {
				return piece{}, false, false
			}
			if whole {
				// Flags for the whole pattern, which only its start may give. Python then
				// fails (a ValueError) on u, since it was told re.ASCII.
				if !first || r.flags&unicodeFlag != 0 {
					return piece{}, false, false
				}
				return piece{}, false, true
			}
			if add&unicodeFlag != 0 {
				return piece{}, false, false // Unicode's classes, which are not ASCII's
			}
		default:
			return piece{}, false, false
		}
	}
	inside := (verbose || add&verboseFlag != 0) && remove&verboseFlag == 0
	if add&typeFlags != 0 {
		flags &^= typeFlags
	}
	body, readable := r.alternation(inside, nested+1, (flags|add)&^remove)
	if !readable || !r.source.match(")") {
		return piece{}, false, false
	}
	body.text, body.whole = "(?:"+body.text+")", true
	body.kind = plainPiece
	body.cost = max(body.cost, 1)
	return body, true, true
}

// look reads the rest of a look ahead, (?=...) or (?!...), or behind, (?<=...) or
// (?<!...), after its "=", "!" or "<". Python has a look behind go back over text of one
// length alone.
func (r *reading) look(char string, verbose bool, nested, flags int) (piece, bool) {
	found := &look{behind: char == "<"}
	if found.behind {
		if char, _ = r.source.get(); char != "=" && char != "!" {
			return piece{}, false
		}
	}
	found.negated = char == "!"
	before := r.looks
	r.looks = nil
	body, readable := r.alternation(verbose, nested+1, flags)
	if !readable || !r.source.match(")") || found.behind && body.width.least != body.width.most {
		return piece{}, false
	}
	found.width = body.width.least
	if found.body, readable = newProgram(body.text, r.looks); !readable {
		return piece{}, false
	}
	r.looks = append(before, found)
	return lookPiece(len(before), body.cost), true
}

// inlineFlags reads the flags after "(?": those turned on and off, and whether they are
// for the whole pattern, (?i), and not a group, (?i:...).
func (r *reading) inlineFlags(char string) (add, remove int, whole, readable bool) {
	more := true
	if char != "-" {
		for {
			flag := flagLetters[char]
			if flag == localeFlag {
				return 0, 0, false, false // L is for bytes, not text
			}
			add |= flag
			if flag&typeFlags != 0 && add&typeFlags != flag {
				return 0, 0, false, false // a, u and L do not go together
			}
			if char, more = r.source.get(); !more {
				return 0, 0, false, false
			}
			if char == ")" || char == "-" || char == ":" {
				break
			}
			if flagLetters[char] == 0 {
				return 0, 0, false, false
			}
		}
	}
	if char == ")" {
		r.flags |= add
		return add, 0, true, true
	}
	if char == "-" {
		if char, more = r.source.get(); !more || flagLetters[char] == 0 {
			return 0, 0, false, false
		}
		for {
			flag := flagLetters[char]
			if flag&typeFlags != 0 {
				return 0, 0, false, false // a, u and L cannot be turned off
			}
			remove |= flag
			if char, more = r.source.get(); !more {
				return 0, 0, false, false
			}
			if char == ":" {
				break
			}
			if flagLetters[char] == 0 {
				return 0, 0, false, false
			}
		}
	}
	if add&remove != 0 {
		return 0, 0, false, false // a flag turned on and off
	}
	return add, remove, false, true
}

// class reads a character class, after its "[".
func (r *reading) class(flags int) (piece, bool) {
	found := runes{}
	members := 0
	negate := r.source.match("^")
	for {
		this, more := r.source.get()
		if !more {
			return piece{}, false
		}
		if this == "]" && members > 0 {
			break
		}
		first, firstIsChar, readable := r.member(this)
		if !readable {
			return piece{}, false
		}
		members++
		if !r.source.match("-") {
			found = append(found, first...)
			continue
		}
		that, more := r.source.get()
		if !more {
			return piece{}, false
		}
		if that == "]" { // a "-" last in the class is itself
			found = append(append(found, first...), span{'-', '-'})
			break
		}
		last, lastIsChar, readable := r.member(that)
		if !readable || !firstIsChar || !lastIsChar || last[0].low < first[0].low {
			return piece{}, false // a range to or from a class (\d-z), or backwards
		}
		found = append(found, span{first[0].low, last[0].low})
	}
	if flags&ignoreCase != 0 {
		found = found.caseless()
	}
	if negate {
		found = found.without()
	}
	return set(found), true
}

// member is what one token of a class stands for: a character (isChar) or a class of
// them (\d, \W).
func (r *reading) member(this string) (found runes, isChar, readable bool) {
	if this[0] != '\\' {
		char := []rune(this)[0]
		return runes{{char, char}}, true, true
	}
	return r.classEscape(this)
}

// category is the class a \d, \D, \s, \S, \w or \W names, as re.ASCII has them.
func category(escape string) (runes, bool) {
	switch escape {
	case `\d`:
		return digitRunes, true
	case `\D`:
		return digitRunes.without(), true
	case `\s`:
		return spaceRunes, true
	case `\S`:
		return spaceRunes.without(), true
	case `\w`:
		return wordRunes, true
	case `\W`:
		return wordRunes.without(), true
	}
	return nil, false
}

// simpleEscapes is the characters a letter after a backslash names.
var simpleEscapes = map[string]rune{
	`\a`: '\a', `\b`: '\b', `\f`: '\f', `\n`: '\n', `\r`: '\r', `\t`: '\t', `\v`: '\v', `\\`: '\\',
}

// classEscape reads an escape inside a class, where \b is a backspace.
func (r *reading) classEscape(escape string) (found runes, isChar, readable bool) {
	if char, simple := simpleEscapes[escape]; simple {
		return runes{{char, char}}, true, true
	}
	if class, named := category(escape); named {
		return class, false, true
	}
	char, readable := r.numbered(escape)
	if !readable {
		code := escape[1:]
		switch {
		case strings.Contains("xuUN", code):
			return nil, false, false
		case strings.Contains(octalDigits, code):
			// Up to three digits of octal, and no more than a byte holds.
			number, _ := strconv.ParseInt(code+r.source.getWhile(2, octalDigits), 8, 32)
			if number > 0o377 {
				return nil, false, false
			}
			char = rune(number)
		case isASCIILetter(code) || strings.Contains(digitChars, code):
			return nil, false, false
		default:
			char = []rune(code)[0]
		}
	}
	return runes{{char, char}}, true, true
}

// escape reads an escape outside a class.
func (r *reading) escape(escape string, flags int) (piece, bool) {
	switch escape {
	case `\A`:
		return assertion(`\A`), true
	case `\Z`:
		return assertion(`\z`), true
	case `\b`:
		return assertion(`\b`), true
	case `\B`:
		r.nonBoundary = true
		if r.emptyText {
			return assertion(runes{}.class()), true
		}
		return assertion(`\B`), true
	}
	if class, named := category(escape); named {
		return set(class), true
	}
	if char, simple := simpleEscapes[escape]; simple {
		return literal(char, flags), true
	}
	if char, readable := r.numbered(escape); readable {
		return literal(char, flags), true
	}
	code := escape[1:]
	switch {
	case strings.Contains("xuUN", code):
		return piece{}, false
	case code == "0":
		number, _ := strconv.ParseInt(code+r.source.getWhile(2, octalDigits), 8, 32)
		return literal(rune(number), flags), true
	case strings.Contains(digitChars, code):
		// Three digits of octal are a character; anything else goes back to a group,
		// which Go's regexp cannot do (and Python refuses when there is no such group).
		if !r.source.nextIn(digitChars) {
			return piece{}, false
		}
		code += r.source.next
		r.source.advance()
		if !strings.Contains(octalDigits, code[:1]) || !strings.Contains(octalDigits, code[1:]) ||
			!r.source.nextIn(octalDigits) {
			return piece{}, false
		}
		code += r.source.next
		r.source.advance()
		number, _ := strconv.ParseInt(code, 8, 32)
		if number > 0o377 {
			return piece{}, false
		}
		return literal(rune(number), flags), true
	case isASCIILetter(code):
		return piece{}, false
	}
	return literal([]rune(code)[0], flags), true
}

// numbered reads \xNN, \uNNNN and \UNNNNNNNN: the character, and false for any other
// escape or one cut short. \N{NAME}, a character by its name, is not read: Go has no
// table of the names.
func (r *reading) numbered(escape string) (rune, bool) {
	width := map[string]int{`\x`: 2, `\u`: 4, `\U`: 8}[escape]
	if width == 0 {
		return 0, false
	}
	digits := r.source.getWhile(width, hexDigits)
	if len(digits) != width {
		return 0, false
	}
	number, _ := strconv.ParseInt(digits, 16, 64)
	if number > int64(lastRune) {
		return 0, false
	}
	return rune(number), true
}

func isASCIILetter(char string) bool {
	return len(char) == 1 && (char[0] >= 'a' && char[0] <= 'z' || char[0] >= 'A' && char[0] <= 'Z')
}
