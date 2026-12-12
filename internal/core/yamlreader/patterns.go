package yamlreader

// The Python's regular expressions, each as a scanner over the text's characters: Go's
// regexp has no lookahead or lookbehind, which the plain text patterns lean on, and
// matches bytes where these positions are characters. Each scanner is named for the
// pattern it stands for, and gives where a match starting at at ends: at itself when
// nothing matches there, as the Python's _end_of does.

// spacesEnd is where the spaces and tabs at at end: _SPACES, [ \t]*.
func (r *reader) spacesEnd(at int) int {
	for at < len(r.text) && (r.text[at] == ' ' || r.text[at] == '\t') {
		at++
	}
	return at
}

// nameEnd is where an anchor's or alias's name at at ends: _NAME, [^ \t\n,\[\]{}]+.
func (r *reader) nameEnd(at int) int {
	for at < len(r.text) && !blank(r.text[at]) && !flowIndicator(r.text[at]) {
		at++
	}
	return at
}

// tagEnd is where the tag at at ends: _TAG, ![^ \t\n,\[\]{}]*.
func (r *reader) tagEnd(at int) int {
	if r.char(at) != '!' {
		return at
	}
	return r.nameEnd(at + 1)
}

// directiveNameEnd is where the directive's name at at ends: _DIRECTIVE_NAME,
// %[^ \t\n]*.
func (r *reader) directiveNameEnd(at int) int {
	if r.char(at) != '%' {
		return at
	}
	at++
	for at < len(r.text) && !blank(r.text[at]) {
		at++
	}
	return at
}

// plainEnd is where plain text on one line, from at, ends: up to a ': ' (or a ':' ending
// the line), a ' #', or the line's end; inside [ ] or { } (flow), also up to , [ ] { }
// and a ':' before one of them.
//
// It is _PLAIN_BLOCK, (?:[^\n:#]|:(?=[^ \t\n])|(?<=[^ \t])#)*, and _PLAIN_FLOW,
// (?:[^\n:#,\[\]{}]|:(?=[^ \t\n,\[\]{}])|(?<=[^ \t])#)*. A ':' is text only with a
// character after it that is none of those: at the end of the text it is not. A '#' is
// text only with a character before it that is no space or tab: the character before at
// counts, as the Python's lookbehind sees it, and a line break is one such, so a '#'
// starting a line (but not the text) is text here.
func (r *reader) plainEnd(at int, flow bool) int {
	for at < len(r.text) {
		char := r.text[at]
		switch {
		case char == '\n':
			return at
		case char == ':':
			if !r.plainAfter(at+1, flow) {
				return at
			}
		case char == '#':
			if at == 0 || r.text[at-1] == ' ' || r.text[at-1] == '\t' {
				return at
			}
		case flow && flowIndicator(char):
			return at
		}
		at++
	}
	return at
}

// plainAfter is whether the character at at lets a - ? or : before it be plain text:
// there is one, and it is no space, tab or line break, nor in flow one of , [ ] { }.
func (r *reader) plainAfter(at int, flow bool) bool {
	char := r.char(at)
	if char == none || blank(char) {
		return false
	}
	return !flow || !flowIndicator(char)
}

// plainStart is whether plain text may start at at: with anything but an indicator, or
// with - ? : before more text.
//
// It is _PLAIN_START_BLOCK, [^ \t\n\-?:,\[\]{}#&*!|>'"%@`]|[-?:](?=[^ \t\n]), and
// _PLAIN_START_FLOW, whose lookahead also refuses , [ ] { }.
func (r *reader) plainStart(at int, flow bool) bool {
	switch r.char(at) {
	case none, ' ', '\t', '\n', ',', '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`':
		return false
	case '-', '?', ':':
		return r.plainAfter(at+1, flow)
	}
	return true
}

// doubleRunEnd is where the run of text inside a double-quoted string, from at, ends: at
// a quote, a backslash or a line break. _DOUBLE_RUN, [^"\\\n]*.
func (r *reader) doubleRunEnd(at int) int {
	for at < len(r.text) && r.text[at] != '"' && r.text[at] != '\\' && r.text[at] != '\n' {
		at++
	}
	return at
}

// singleRunEnd is where the run of text inside a single-quoted string, from at, ends: at
// a quote or a line break. _SINGLE_RUN, [^'\n]*.
func (r *reader) singleRunEnd(at int) int {
	for at < len(r.text) && r.text[at] != '\'' && r.text[at] != '\n' {
		at++
	}
	return at
}
