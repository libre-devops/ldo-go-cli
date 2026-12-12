package yamlreader

import (
	"strconv"
	"strings"
)

// Scalars ---------------------------------------------------------------------------------

func (r *reader) blockScalar(parent int) scalar {
	at := r.pos
	fold := r.peek(0) == '>'
	r.pos++
	chomp, explicit := r.blockHeader()
	lines, trailing, ended := r.blockLines(parent, explicit)
	body := ""
	if len(lines) > 0 {
		if fold {
			body = folded(lines)
		} else {
			body = strings.Join(lines, "\n")
		}
	}
	text := chomped(body, len(lines) > 0, ended, trailing, chomp)
	return scalar{text: text, plain: false, at: at}
}

// blockHeader is a block's chomping indicator and indentation indicator, in either order.
func (r *reader) blockHeader() (string, int) {
	chomp, explicit := clip, 0
header:
	for range 2 {
		char := r.peek(0)
		switch {
		case (char == '+' || char == '-') && chomp == clip:
			chomp = strip
			if char == '+' {
				chomp = keep
			}
		case char >= '1' && char <= '9' && explicit == 0:
			explicit = int(char - '0')
		case char == '0':
			panic(r.fail("not-yaml", "not YAML: an indentation indicator of 0"))
		default:
			break header
		}
		r.pos++
	}
	if !r.lineEnds() {
		panic(r.fail(
			"not-yaml",
			"not YAML: more on the line after a block's | or >",
			because("the block starts on the next line"),
		))
	}
	return chomp, explicit
}

// blockLines is a block's lines after its header, without the block's indent (empty ones
// empty), up to its last line of text; then how many empty lines follow that, and whether
// that last line ended with a line break.
func (r *reader) blockLines(parent, explicit int) ([]string, int, bool) {
	if r.peek(0) == none {
		return nil, 0, false
	}
	start := r.pos + 1
	indent := max(parent, 0) + explicit
	if explicit == 0 {
		indent = r.blockIndent(start, parent)
	}
	var lines []string
	empty := 0
	ended := false
	at := start
	for at < len(r.text) {
		end := r.lineEnd(at)
		line := r.text[at:end]
		switch {
		case onlySpaces(line) && len(line) <= indent:
			if end < len(r.text) {
				empty++
			}
		case leadingSpaces(line) >= indent:
			for range empty {
				lines = append(lines, "")
			}
			lines = append(lines, string(line[indent:]))
			empty = 0
			ended = end < len(r.text)
		default:
			return lines, empty, ended
		}
		r.pos = end
		at = end + 1
	}
	return lines, empty, ended
}

// blockIndent is a block's indent, from its first line of text. Empty lines before that
// may not be indented more.
func (r *reader) blockIndent(start, parent int) int {
	least := max(parent+1, 1)
	widest := 0
	at := start
	for at < len(r.text) {
		end := r.lineEnd(at)
		line := r.text[at:end]
		if !onlySpaces(line) {
			spaces := leadingSpaces(line)
			if spaces < least {
				break
			}
			if widest > spaces {
				panic(r.fail(
					"not-yaml",
					"not YAML: a block's first line of text",
					atOffset(at+spaces),
					because("an empty line before it is indented more"),
				))
			}
			return spaces
		}
		widest = max(widest, len(line))
		at = end + 1
	}
	return max(least, widest)
}

// quoted is the text of the quoted string here.
func (r *reader) quoted() string {
	return string(r.quotedText())
}

// quotedScalar is the quoted string here, which starts a node at at, as a scalar.
func (r *reader) quotedScalar(at int) scalar {
	text := r.quotedText()
	return scalar{text: string(text), plain: false, at: at, lone: lone(text)}
}

func (r *reader) quotedText() []rune {
	if r.peek(0) == '"' {
		return r.doubleQuoted()
	}
	return []rune(r.singleQuoted())
}

func (r *reader) doubleQuoted() []rune {
	start := r.pos
	r.pos++
	var parts []rune
	for {
		end := r.doubleRunEnd(r.pos)
		chunk := r.text[r.pos:end]
		r.pos = end
		char := r.peek(0)
		if char == '\n' {
			chunk = trimmedRight(chunk)
		}
		parts = append(parts, chunk...)
		switch char {
		case '"':
			r.pos++
			return paired(parts)
		case '\\':
			parts = append(parts, r.escape(start)...)
		case '\n':
			parts = append(parts, []rune(r.quotedBreak(start, false))...)
		default:
			panic(r.unclosed(start))
		}
	}
}

// escape is what the escape here, in a double-quoted string opening at start, stands for.
func (r *reader) escape(start int) []rune {
	at := r.pos
	code := r.peek(1)
	if code == '\n' {
		r.pos++
		return []rune(r.quotedBreak(start, true))
	}
	if code == none {
		panic(r.unclosed(start))
	}
	r.pos += 2
	if char, known := escapes[code]; known {
		return []rune{char}
	}
	if digits, known := hexEscapes[code]; known {
		return []rune{r.hexEscape(at, code, digits)}
	}
	panic(r.fail("not-yaml", "not YAML: \\"+string(code)+" is not an escape YAML has", atOffset(at)))
}

// hexEscape is the character a \x, \u or \U escape written at at names, in digits hex
// digits. It may be half of a surrogate pair, which paired joins to its other half.
func (r *reader) hexEscape(at int, code rune, digits int) rune {
	given := r.text[r.pos:min(r.pos+digits, len(r.text))]
	if len(given) != digits || !hexDigits(given) {
		panic(r.fail(
			"not-yaml",
			"not YAML: \\"+string(code)+" needs "+strconv.Itoa(digits)+" hex digits after it",
			atOffset(at),
		))
	}
	r.pos += digits
	char, _ := strconv.ParseInt(string(given), 16, 64)
	if char > 0x10FFFF {
		panic(r.fail("not-yaml", "not YAML: \\"+string(code)+string(given)+" is past Unicode", atOffset(at)))
	}
	return rune(char)
}

// hexDigits reports whether text is hex digits, and at least one.
func hexDigits(text []rune) bool {
	for _, char := range text {
		digit := char >= '0' && char <= '9'
		if !digit && !(char >= 'a' && char <= 'f') && !(char >= 'A' && char <= 'F') {
			return false
		}
	}
	return len(text) > 0
}

// quotedBreak is the line breaks inside a quoted string, from here: one becomes a space,
// and each empty line after it a line break. After a backslash, the first is dropped.
func (r *reader) quotedBreak(start int, escaped bool) string {
	breaks := 0
	for r.peek(0) == '\n' {
		r.pos++
		breaks++
		if r.marker() != "" {
			panic(r.unclosed(start))
		}
		r.skipSpaces()
	}
	if r.peek(0) == none {
		panic(r.unclosed(start))
	}
	if escaped || breaks > 1 {
		return strings.Repeat("\n", breaks-1)
	}
	return " "
}

func (r *reader) singleQuoted() string {
	start := r.pos
	r.pos++
	var parts strings.Builder
	for {
		end := r.singleRunEnd(r.pos)
		chunk := r.text[r.pos:end]
		r.pos = end
		char := r.peek(0)
		switch {
		case char == '\n':
			parts.WriteString(string(trimmedRight(chunk)))
			parts.WriteString(r.quotedBreak(start, false))
		case char == '\'' && r.peek(1) == '\'':
			parts.WriteString(string(chunk) + "'")
			r.pos += 2
		case char == '\'':
			r.pos++
			parts.WriteString(string(chunk))
			return parts.String()
		default:
			panic(r.unclosed(start))
		}
	}
}

func (r *reader) unclosed(start int) *NotYAMLError {
	return r.fail("unclosed-quote", "not YAML: the quoted string", atOffset(start), because("it never closes"))
}

// trimmedRight is text without the spaces and tabs it ends with.
func trimmedRight(text []rune) []rune {
	end := len(text)
	for end > 0 && (text[end-1] == ' ' || text[end-1] == '\t') {
		end--
	}
	return text[:end]
}

// plain is plain text, over as many lines as continue it: a line break between lines
// becomes a space, and each empty line between them a line break.
func (r *reader) plain(parent int, flow bool) string {
	if !r.plainStart(r.pos, flow) {
		panic(r.cannotStart())
	}
	var text strings.Builder
	text.WriteString(r.plainLine(flow))
	for {
		back := r.pos
		breaks := r.plainContinues(parent, flow)
		if breaks == 0 {
			r.pos = back
			return text.String()
		}
		if breaks == 1 {
			text.WriteString(" ")
		} else {
			text.WriteString(strings.Repeat("\n", breaks-1))
		}
		text.WriteString(r.plainLine(flow))
	}
}

func (r *reader) plainLine(flow bool) string {
	end := r.plainEnd(r.pos, flow)
	line := trimmedRight(r.text[r.pos:end])
	r.pos += len(line)
	return string(line)
}

// plainContinues is how many line breaks there are before the line that continues plain
// text, moving to that line's text; 0 when the text does not continue.
func (r *reader) plainContinues(parent int, flow bool) int {
	r.skipSpaces()
	breaks := 0
	indent := 0
	for r.peek(0) == '\n' {
		r.pos++
		breaks++
		if r.marker() != "" {
			return 0
		}
		lineStart := r.pos
		r.skipSpaces()
		indent = leadingSpaces(r.text[lineStart:r.pos])
	}
	if char := r.peek(0); char == none || char == '#' {
		return 0
	}
	var ends bool
	if flow {
		ends = flowIndicator(r.peek(0)) || r.colonAt(r.pos)
	} else {
		ends = indent <= parent || r.keyAhead()
	}
	if ends {
		return 0
	}
	return breaks
}

func (r *reader) cannotStart() *NotYAMLError {
	found, known := cannotStart[r.peek(0)]
	if !known {
		found = refusedStart{"no value here", ""}
	}
	return r.fail("not-yaml", "not YAML: "+found.what, because(found.why))
}

func (r *reader) refuseExplicitKey() {
	if r.peek(0) == '?' && afterIndicator(r.peek(1)) {
		panic(r.fail("complex-key", "an explicit key (?)", because(keyWhy)))
	}
}
