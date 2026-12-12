package yamlreader

import (
	"regexp"
	"sort"
	"strconv"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// none is the character past the end of the text: there is none.
const none rune = -1

// directiveForm is a %YAML directive's whole line, and the version it names.
var directiveForm = regexp.MustCompile(`^%YAML[ \t]+(1\.[0-9]+)[ \t]*(?:#.*)?$`)

// escapes is what each escape in a double-quoted string stands for, by the character
// after its backslash.
var escapes = map[rune]rune{
	'0':  0,
	'a':  '\a',
	'b':  '\b',
	't':  '\t',
	'\t': '\t',
	'n':  '\n',
	'v':  '\v',
	'f':  '\f',
	'r':  '\r',
	'e':  0x1b,
	' ':  ' ',
	'"':  '"',
	'/':  '/',
	'\\': '\\',
	'N':  0x85,
	'_':  0xa0,
	'L':  0x2028,
	'P':  0x2029,
}

// hexEscapes is how many hex digits each numbered escape takes.
var hexEscapes = map[rune]int{'x': 2, 'u': 4, 'U': 8}

// A ? with nothing after it: YAML reads that as a null key, which JSON cannot have.
const (
	noKeyRule = "complex-key"
	noKey     = "an explicit key (?) with no key"
)

// refusedStart is what cannot start a value, and why.
type refusedStart struct {
	what string
	why  string
}

var cannotStart = map[rune]refusedStart{
	']': {"a ] with no [ before it", ""},
	'}': {"a } with no { before it", ""},
	',': {"a , with no value before it", ""},
	'|': {"a | block inside [ ] or { }", ""},
	'>': {"a > block inside [ ] or { }", ""},
	'-': {"a - with nothing after it", ""},
	':': {"a : with no key before it", ""},
	'@': {"a value starting with @", "YAML keeps @ for later, so quote it"},
	'`': {"a value starting with `", "YAML keeps ` for later, so quote it"},
	'%': {"a value starting with %", "quote it"},
}

// notKeys is, where a key should be, what was there instead.
var notKeys = map[rune]string{
	'?': "an explicit key (?) that is not text",
	'[': "a list or map as a key",
	'{': "a list or map as a key",
	'*': "an alias as a key",
	'&': "an anchor or tag on a key",
	'!': "an anchor or tag on a key",
}

const keyWhy = "a key here is plain or quoted text on one line, as JSON's keys are text"

// afterIndicator reports whether char may follow an indicator (- : --- ...): a space, a
// tab, a line break or the end.
func afterIndicator(char rune) bool {
	return char == none || char == ' ' || char == '\t' || char == '\n'
}

// flowIndicator reports whether char is one of , [ ] { }.
func flowIndicator(char rune) bool {
	return char == ',' || char == '[' || char == ']' || char == '{' || char == '}'
}

// Where reading is ------------------------------------------------------------------------

// peek is the character ahead of where reading has reached; none past the end.
func (r *reader) peek(ahead int) rune {
	return r.char(r.pos + ahead)
}

// char is the character at at; none past the end.
func (r *reader) char(at int) rune {
	if at < 0 || at >= len(r.text) {
		return none
	}
	return r.text[at]
}

// find is where char first is at or after at, or -1.
func (r *reader) find(char rune, at int) int {
	for ; at < len(r.text); at++ {
		if r.text[at] == char {
			return at
		}
	}
	return -1
}

// tabBetween is where the first tab from start up to end is, or -1.
func (r *reader) tabBetween(start, end int) int {
	for at := start; at < end; at++ {
		if r.text[at] == '\t' {
			return at
		}
	}
	return -1
}

// lineEnd is where the line at ends: its line break, or the end of the text.
func (r *reader) lineEnd(at int) int {
	end := r.find('\n', at)
	if end < 0 {
		return len(r.text)
	}
	return end
}

// column is how far into its line where reading has reached is, from 0.
func (r *reader) column() int {
	return r.columnAt(r.pos)
}

// columnAt is how far into its line at is, from 0.
func (r *reader) columnAt(at int) int {
	return at - r.starts[r.line(at)-1]
}

// line is the line at is on, from 1.
func (r *reader) line(at int) int {
	// How many lines start at or before at.
	return sort.SearchInts(r.starts, at+1)
}

// seen keeps a plain key or value, when checking. A flow key is read as a value first,
// and keeping it again as a key at the same place replaces that.
func (r *reader) seen(text string, at int, key bool) {
	if r.plains != nil && text != "" {
		r.plains[at] = seen{text, key}
	}
}

// placedMap keeps where each of a map's keys and values was written, when checking.
func (r *reader) placedMap(mapping yamltext.Ordered, places map[string]written) {
	if r.plains != nil && len(mapping) > 0 {
		r.maps[&mapping[0]] = places
	}
}

// placedList is items with no room to grow in (an alias gives the very list, and two
// holders adding an item each must not write over one another), keeping where each
// starts, when checking.
func (r *reader) placedList(items []any, starts []int) []any {
	items = items[:len(items):len(items)]
	if r.plains != nil && len(items) > 0 {
		r.lists[&items[0]] = starts
	}
	return items
}

// mapPlaces is where a map's keys and values were written, as kept.
func (r *reader) mapPlaces(mapping yamltext.Ordered) map[string]written {
	if len(mapping) == 0 {
		return nil
	}
	return r.maps[&mapping[0]]
}

// places is where each key and value in documents, as read, was written.
func (r *reader) places(documents []any) *Places {
	return &Places{documents: documents, roots: r.roots, maps: r.maps, lists: r.lists, place: r.place}
}

// place is at as a line and column, from 1.
func (r *reader) place(at int) (line, column int) {
	line = r.line(at)
	return line, at - r.starts[line-1] + 1
}

func (r *reader) skipSpaces() {
	r.pos = r.spacesEnd(r.pos)
}

// lineEnds is whether nothing but spaces and a comment is left on this line, moving past
// them.
func (r *reader) lineEnds() bool {
	r.skipSpaces()
	if r.peek(0) == '#' && (r.pos == 0 || blank(r.text[r.pos-1])) {
		r.pos = r.lineEnd(r.pos)
	}
	return r.peek(0) == none || r.peek(0) == '\n'
}

// blank reports whether char is a space, a tab or a line break.
func blank(char rune) bool {
	return char == ' ' || char == '\t' || char == '\n'
}

// nextContent moves past spaces, comments and line breaks to the next content; false at
// the end. In block style (not flow) a tab before content at the start of a line is
// refused.
func (r *reader) nextContent(flow bool) bool {
	for {
		start := r.pos
		if !r.lineEnds() {
			if !flow && r.columnAt(start) == 0 {
				if tab := r.tabBetween(start, r.pos); tab >= 0 {
					panic(r.fail(
						"tab-indent",
						"not YAML: a tab in the indentation",
						atOffset(tab),
						withHint("YAML indents with spaces only"),
					))
				}
			}
			return true
		}
		if r.peek(0) == none {
			return false
		}
		r.pos++
	}
}

// marker is --- or ... when one starts here, at the start of a line; else empty.
func (r *reader) marker() string {
	if r.column() != 0 || r.pos+3 > len(r.text) {
		return ""
	}
	mark := string(r.text[r.pos : r.pos+3])
	if mark != "---" && mark != "..." {
		return ""
	}
	if afterIndicator(r.char(r.pos + 3)) {
		return mark
	}
	return ""
}

func (r *reader) atDash() bool {
	return r.peek(0) == '-' && afterIndicator(r.peek(1))
}

func (r *reader) colonAt(at int) bool {
	return r.char(at) == ':' && afterIndicator(r.char(at+1))
}

// keyAhead is whether a key and its colon start here, on this line: plain or quoted text.
func (r *reader) keyAhead() bool {
	if char := r.peek(0); char == '"' || char == '\'' {
		end := r.quoteEnd(r.pos)
		return end >= 0 && r.colonAt(r.spacesEnd(end))
	}
	if !r.plainStart(r.pos, false) {
		return false
	}
	end := r.plainEnd(r.pos, false)
	return r.char(end) == ':'
}

// quoteEnd is just past the closing quote of the string opening at at, if it closes on
// its own line; else -1.
func (r *reader) quoteEnd(at int) int {
	quote := r.text[at]
	at++
	for at < len(r.text) {
		char := r.text[at]
		switch {
		case char == '\n':
			return -1
		case char == '\\' && quote == '"':
			if r.char(at+1) == '\n' {
				at++
			} else {
				at += 2
			}
		case char == quote && quote == '\'' && r.char(at+1) == '\'':
			at += 2
		case char == quote:
			return at + 1
		default:
			at++
		}
	}
	return -1
}

// name is the anchor's or alias's name here, moving past it; empty when there is none.
func (r *reader) name() string {
	end := r.nameEnd(r.pos)
	name := string(r.text[r.pos:end])
	r.pos = end
	return name
}

func (r *reader) note(at int, severity, rule, message string) {
	line, column := r.place(at)
	r.notes = append(r.notes, jsontext.Note{Line: line, Column: column, Severity: severity, Rule: rule, Message: message})
}

// refusal is what fail is told beyond the rule and what was found: where (where reading
// has reached, unless said), why, and a hint.
type refusal struct {
	at   int
	why  string
	hint string
}

// atOffset places a refusal at at, and not where reading has reached.
func atOffset(at int) func(*refusal) {
	return func(found *refusal) { found.at = at }
}

// because gives a refusal its why.
func because(why string) func(*refusal) {
	return func(found *refusal) { found.why = why }
}

// withHint gives a refusal a hint: what to do about it.
func withHint(hint string) func(*refusal) {
	return func(found *refusal) { found.hint = hint }
}

// fail is the error for what, at where reading has reached unless atOffset says where.
func (r *reader) fail(rule, what string, details ...func(*refusal)) *NotYAMLError {
	found := refusal{at: r.pos}
	for _, detail := range details {
		detail(&found)
	}
	line, column := r.place(found.at)
	why := ""
	if found.why != "" {
		why = ": " + found.why
	}
	message := what + " at line " + strconv.Itoa(line) + ", column " + strconv.Itoa(column) + why
	return &NotYAMLError{
		Line:   line,
		Column: column,
		Rule:   rule,
		Detail: what + why,
		input:  &errs.Error{Kind: errs.Input, Message: message, Hint: found.hint},
	}
}
