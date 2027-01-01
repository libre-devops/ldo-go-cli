package terraform

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Terraform's configuration language read as far as the checks need: the attributes and
// blocks of a text, and the exact place of each value, so that one can be changed without
// touching the rest. Policy files and a module's own files read alike.
//
// Not a parser, and no judge of what it reads: tfpolicy and terraform are. It follows
// strings, the templates in them, brackets, comments and heredocs only to know where a value
// or a block ends, and refuses only a text it cannot find its way through. Split splits a
// module's files into whole blocks, to move them; this looks inside them.

// UnreadableError is a text that cannot be read: the Line of what is wrong, and the Reason.
type UnreadableError struct {
	Line   int
	Reason string
}

func (e *UnreadableError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Reason) }

// Value is an attribute's value: its Text as it is written, without a comment before or
// after it; where that starts and ends, in bytes; the line it starts on; and Bare, the text
// without the comments inside it either, for a value that is looked into.
type Value struct {
	Text  string
	Start int
	End   int
	Line  int
	Bare  string
}

// White is what Python's \s matches, more than Go's does, so that both tools find the same.
const White = `[\s\v\x1c-\x1f\x{85}\pZ]`

// Field is the string an object gives key, written with = or a colon, and quoted or not;
// "" when it gives it none.
func (v Value) Field(key string) string {
	pattern := regexp.MustCompile(`(?:^|[^\pL\pN_-])` + regexp.QuoteMeta(key) + `"?` + White + `*[=:]` + White + `*"([^"]*)"`)
	if found := pattern.FindStringSubmatch(v.Bare); found != nil {
		return found[1]
	}
	return ""
}

// Attribute is a name and the value it is given.
type Attribute struct {
	Name string
	Value
}

// Body is what a file or a block holds: its attributes, each name once, and its blocks, in
// the order of the text.
type Body struct {
	Attributes []Attribute
	Blocks     []*Block
}

// Get is the value of the attribute called name, and whether there is one.
func (b *Body) Get(name string) (Value, bool) {
	for _, attribute := range b.Attributes {
		if attribute.Name == name {
			return attribute.Value, true
		}
	}
	return Value{}, false
}

// Has reports whether there is an attribute called name.
func (b *Body) Has(name string) bool {
	_, has := b.Get(name)
	return has
}

// set gives name a value: in the place of the one it had, if it had one.
func (b *Body) set(name string, value Value) {
	for index := range b.Attributes {
		if b.Attributes[index].Name == name {
			b.Attributes[index].Value = value
			return
		}
	}
	b.Attributes = append(b.Attributes, Attribute{name, value})
}

// Of is its own blocks of these types, in the order of the text.
func (b *Body) Of(types ...string) []*Block {
	var found []*Block
	for _, block := range b.Blocks {
		if slices.Contains(types, block.Type) {
			found = append(found, block)
		}
	}
	return found
}

// AllBlocks is every block in it, however deep, in no order.
func (b *Body) AllBlocks() []*Block {
	found := slices.Clone(b.Blocks)
	for index := 0; index < len(found); index++ { // over a list that grows as it goes
		found = append(found, found[index].Blocks...)
	}
	return found
}

// Block is a block: its type, its labels, where it starts and on which line, and what it
// holds.
type Block struct {
	Body
	Type   string
	Labels []string
	Start  int
	Line   int
}

// Name is the last label, which tells it from others of its type; its type without one.
func (b *Block) Name() string {
	if len(b.Labels) == 0 {
		return b.Type
	}
	return b.Labels[len(b.Labels)-1]
}

// Read is what text, a whole file, holds. An *UnreadableError, with the line, when a string,
// a bracket or a block does not close, or something is neither an attribute nor a block.
func Read(text string) (*Body, error) {
	file := &Body{}
	r := &reader{text: text, within: []openBlock{{body: file}}}
	for at := r.space(0); at < len(text); at = r.space(at) {
		if text[at] == '}' && len(r.within) > 1 {
			r.within = r.within[:len(r.within)-1]
			at++
			continue
		}
		next, err := r.statement(at)
		if err != nil {
			return nil, err
		}
		at = next
	}
	if last := r.within[len(r.within)-1]; last.body != file {
		return nil, r.unreadable(last.brace, "a block is not closed")
	}
	return file, nil
}

// reader is a text being read, and what is open at the place it has got to.
type reader struct {
	text string
	// within is the file, then each block in it that is not closed yet.
	within []openBlock
	// inside is each quote, bracket and template that is open in the value being read.
	inside []opening
}

// openBlock is what a block holds so far, and where its brace is; or the file, with none.
type openBlock struct {
	body  *Body
	brace int
}

// opening is a quote, a bracket or the start of a template, and where it is.
type opening struct {
	kind byte
	at   int
}

const (
	quote = '"'
	// template is what is open inside a ${ } or a %{ }.
	template = '$'
)

// statement reads the attribute or the start of a block at start, into the block it is in:
// where reading goes on.
func (r *reader) statement(start int) (int, error) {
	end := r.name(start)
	if end == start {
		_, size := utf8.DecodeRuneInString(r.text[start:])
		return 0, r.unreadable(start, "'%s' starts neither an attribute nor a block", r.text[start:start+size])
	}
	name := r.text[start:end]
	labels, at, err := r.labels(end)
	if err != nil {
		return 0, err
	}
	into := r.within[len(r.within)-1].body
	switch {
	case at == len(r.text):
		return 0, r.unreadable(start, "'%s' has no value", name)
	case r.text[at] == '=' && len(labels) == 0:
		value, next, err := r.value(r.blank(at + 1))
		if err != nil {
			return 0, err
		}
		into.set(name, value)
		return next, nil
	case r.text[at] == '{':
		block := &Block{Type: name, Labels: labels, Start: start, Line: r.line(start)}
		into.Blocks = append(into.Blocks, block)
		r.within = append(r.within, openBlock{&block.Body, at})
		return at + 1, nil
	}
	return 0, r.unreadable(at, "'%s' is followed by neither '=' nor '{'", name)
}

// labels are those from at, quoted or bare, and where what follows them starts.
func (r *reader) labels(at int) ([]string, int, error) {
	labels := []string{}
	for {
		at = r.blank(at)
		if strings.HasPrefix(r.text[at:], `"`) {
			quoted, next, err := r.label(at)
			if err != nil {
				return nil, 0, err
			}
			labels = append(labels, quoted.Text[1:len(quoted.Text)-1])
			at = next
			continue
		}
		end := r.name(at)
		if end == at {
			return labels, at, nil
		}
		labels = append(labels, r.text[at:end])
		at = end
	}
}

// value reads the value that starts at start, and says where reading goes on: at the end of
// its line, or at the brace that closes the block it is in. Inside brackets a value goes on
// over the end of a line.
func (r *reader) value(start int) (Value, int, error) {
	return r.valueUntil(start, func(at int) bool { return strings.IndexByte("\r\n)]}", r.text[at]) >= 0 })
}

// label reads the quoted label that starts at start, as a value that ends with its string.
func (r *reader) label(start int) (Value, int, error) {
	return r.valueUntil(start, func(at int) bool { return at > start })
}

// valueUntil reads the value that starts at start up to where ends says that it does, at a
// place where nothing in it is open.
func (r *reader) valueUntil(start int, ends func(at int) bool) (Value, int, error) {
	r.inside = r.inside[:0]
	var bare strings.Builder
	at, end := start, start
	for at < len(r.text) && (len(r.inside) > 0 || !ends(at)) {
		before := at
		var err error
		switch {
		case r.inString():
			at, err = r.stringStep(at)
			end = at
		case r.comment(at) > at:
			at = r.comment(at)
			continue
		case r.whiteAt(at) > 0:
			at += r.whiteAt(at)
		default:
			at, err = r.codeStep(at)
			end = at
		}
		if err != nil {
			return Value{}, 0, err
		}
		bare.WriteString(r.text[before:at])
	}
	switch {
	case r.inString():
		return Value{}, 0, r.unreadable(r.inside[len(r.inside)-1].at, "a string is not closed")
	case len(r.inside) > 0:
		// A value may go on for many lines: a template that is open in it is nearer to what is
		// wrong.
		wrong := start
		for _, open := range r.inside {
			if open.kind == template {
				wrong = open.at
			}
		}
		return Value{}, 0, r.unreadable(wrong, "a bracket is not closed")
	}
	text := r.text[start:end]
	return Value{Text: text, Start: start, End: end, Line: r.line(start), Bare: util.PythonStrip(bare.String())}, at, nil
}

// inString reports whether what is open innermost is a string.
func (r *reader) inString() bool {
	return len(r.inside) > 0 && r.inside[len(r.inside)-1].kind == quote
}

// stringStep is one step in a string: over its text, past the quote that closes it, or into
// a template, which may hold strings of its own.
func (r *reader) stringStep(at int) (int, error) {
	if next := r.stringText(at); next > at {
		return next, nil
	}
	switch {
	case r.text[at] == quote:
		r.inside = r.inside[:len(r.inside)-1]
		return at + 1, nil
	case r.templateAt(at):
		r.inside = append(r.inside, opening{template, at})
		return at + 2, nil
	}
	return 0, r.unreadable(r.inside[len(r.inside)-1].at, "a string is not closed")
}

// stringText is where the text of a string stops: at a quote, at a template, or at the end of
// the line. $${ and %%{ are text, and start no template.
func (r *reader) stringText(at int) int {
	for at < len(r.text) {
		rest := r.text[at:]
		switch {
		case strings.HasPrefix(rest, "$${"), strings.HasPrefix(rest, "%%{"):
			at += 3
		case rest[0] == quote, r.lineEnds(at), r.templateAt(at):
			return at
		case rest[0] == '\\' && (len(rest) == 1 || r.lineEnds(at+1)):
			return at
		case rest[0] == '\\':
			at += 2
		default:
			at++
		}
	}
	return at
}

// codeStep is one step outside a string: past a quote or a bracket, or over a word or a
// heredoc.
func (r *reader) codeStep(at int) (int, error) {
	switch char := r.text[at]; char {
	case quote, '(', '[', '{':
		r.inside = append(r.inside, opening{char, at})
		return at + 1, nil
	case ')', ']', '}':
		r.inside = r.inside[:len(r.inside)-1]
		return at + 1, nil
	}
	if next := r.word(at); next > at {
		return next, nil
	}
	if next := r.heredoc(at); next > at {
		return next, nil
	}
	return 0, r.unreadable(at, "a heredoc or a comment is not closed")
}

// Each of these is where a thing that starts at at ends, and at itself when there is none
// there.

// space is what lies between attributes and blocks: white space, and comments.
func (r *reader) space(at int) int {
	for at < len(r.text) {
		next := r.comment(at)
		if next == at {
			next += r.whiteAt(at)
		}
		if next == at {
			break
		}
		at = next
	}
	return at
}

// blank is what may lie between the parts of a line: blanks, and comments that close.
func (r *reader) blank(at int) int {
	for at < len(r.text) {
		next := at
		switch {
		case r.text[at] == ' ' || r.text[at] == '\t':
			next++
		case strings.HasPrefix(r.text[at:], "/*"):
			next = r.comment(at)
		}
		if next == at {
			break
		}
		at = next
	}
	return at
}

// comment is one that closes, or one to the end of the line.
func (r *reader) comment(at int) int {
	rest := r.text[at:]
	switch {
	case strings.HasPrefix(rest, "#"), strings.HasPrefix(rest, "//"):
		line, _, _ := strings.Cut(rest, "\n")
		return at + len(line)
	case strings.HasPrefix(rest, "/*"):
		if length := strings.Index(rest[2:], "*/"); length >= 0 {
			return at + 2 + length + 2
		}
	}
	return at
}

// name is a name as HCL has them, which may hold a hyphen but not start with one.
func (r *reader) name(at int) int {
	for index, char := range r.text[at:] {
		ofWord := char == '_' || unicode.IsLetter(char) || unicode.IsNumber(char)
		starts := ofWord && !unicode.IsDigit(char)
		if (index == 0 && !starts) || (!ofWord && char != '-') {
			return at + index
		}
	}
	return len(r.text)
}

// word is a run of code with no white space, quote, bracket, comment or heredoc in it.
func (r *reader) word(at int) int {
	for at < len(r.text) {
		rest := r.text[at:]
		if r.whiteAt(at) > 0 || strings.IndexByte(`"#()[]{}`, rest[0]) >= 0 ||
			strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "/*") || strings.HasPrefix(rest, "<<") {
			break
		}
		_, size := utf8.DecodeRuneInString(rest)
		at += size
	}
	return at
}

// heredoc is one with the word that closes it, on a line of its own.
func (r *reader) heredoc(at int) int {
	if !strings.HasPrefix(r.text[at:], "<<") {
		return at
	}
	start := at + len("<<")
	if strings.HasPrefix(r.text[start:], "-") {
		start++
	}
	end := r.name(start)
	word := r.text[start:end]
	rest := strings.TrimPrefix(strings.TrimLeft(r.text[end:], " \t"), "\r")
	rest, opens := strings.CutPrefix(rest, "\n")
	if word == "" || !opens {
		return at
	}
	for {
		line, below, more := strings.Cut(rest, "\n")
		if more {
			line = strings.TrimSuffix(line, "\r")
		}
		if strings.Trim(line, " \t") == word {
			return len(r.text) - len(rest) + strings.Index(line, word) + len(word)
		}
		if !more {
			return at
		}
		rest = below
	}
}

// whiteAt is the length of the white space character at at: 0 when it is none.
func (r *reader) whiteAt(at int) int {
	if char, size := utf8.DecodeRuneInString(r.text[at:]); util.PythonSpace(char) {
		return size
	}
	return 0
}

func (r *reader) lineEnds(at int) bool {
	return at < len(r.text) && (r.text[at] == '\r' || r.text[at] == '\n')
}

func (r *reader) templateAt(at int) bool {
	return strings.HasPrefix(r.text[at:], "${") || strings.HasPrefix(r.text[at:], "%{")
}

func (r *reader) line(at int) int { return strings.Count(r.text[:at], "\n") + 1 }

func (r *reader) unreadable(at int, format string, args ...any) error {
	return &UnreadableError{Line: r.line(at), Reason: fmt.Sprintf(format, args...)}
}
