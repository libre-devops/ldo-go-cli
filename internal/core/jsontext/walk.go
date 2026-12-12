package jsontext

import (
	"fmt"
	"sort"
	"strings"
)

// Bare words other languages write for JSON's own: repairing writes JSON's.
var literals = map[string]string{"True": "true", "False": "false", "None": "null", "undefined": "null"}

// Bare words for numbers JSON cannot hold: repairing writes null.
var nonFinite = map[string]bool{"NaN": true, "Infinity": true, "-Infinity": true}

// Bare words that are a value, in JSON or once repaired. Any other is not a document.
var valueWords = map[string]bool{
	"true": true, "false": true, "null": true,
	"True": true, "False": true, "None": true, "undefined": true,
	"NaN": true, "Infinity": true, "-Infinity": true,
}

// jsonEscapes is what may follow a backslash in JSON: anything else after a backslash in
// a single-quoted string loses it.
const jsonEscapes = `"\/bfnrtu`

// repair is one thing repairing changes: where, by which rule, said as done and as a
// problem.
type repair struct {
	line   int
	column int
	rule   string
	done   string
	wrong  string
}

func (r repair) fixed() Note {
	return Note{Line: r.line, Column: r.column, Severity: "fixed", Rule: r.rule, Message: r.done}
}

func (r repair) problem() Note {
	return Note{Line: r.line, Column: r.column, Severity: "error", Rule: r.rule, Message: r.wrong}
}

// piece is a part of the repaired text: what was written, how long it is in characters,
// and the token it was written for.
type piece struct {
	written string
	length  int
	token   token
}

// walk is one pass over the text's tokens: the repaired text, piece by piece with where
// each came from, and each repair made.
type walk struct {
	tokens  []token
	lines   lines
	repairs []repair
	pieces  []piece
	// depth is the brackets open where the pass has got to.
	depth []string
	// endedLine is the line the last top-level document ended on; 0 before any.
	endedLine int
}

func newWalk(text []rune) *walk {
	w := &walk{tokens: tokens(text), lines: newLines(text)}
	for index := range w.tokens {
		w.token(index)
	}
	return w
}

// text is the text with every repair made.
func (w *walk) text() []rune {
	var written strings.Builder
	for _, piece := range w.pieces {
		written.WriteString(piece.written)
	}
	return []rune(written.String())
}

// rules is the rules the repairs follow, each once, in the order first met.
func (w *walk) rules() []string {
	rules := []string{}
	seen := map[string]bool{}
	for _, repair := range w.repairs {
		if !seen[repair.rule] {
			seen[repair.rule] = true
			rules = append(rules, repair.rule)
		}
	}
	return rules
}

// original is where position in the repaired text was in the text as given: the line and
// column of the token it was written for, and as far into it as the token goes.
func (w *walk) original(position int) (int, int) {
	if len(w.pieces) == 0 {
		return 1, 1
	}
	starts := make([]int, len(w.pieces))
	total := 0
	for index, piece := range w.pieces {
		starts[index] = total
		total += piece.length
	}
	index := max(sort.SearchInts(starts, position+1)-1, 0)
	token := w.pieces[index].token
	inside := min(position-starts[index], max(token.length-1, 0))
	return w.lines.at(token.offset + inside)
}

// firstKey is a key as first given in an object, and where, in words.
type firstKey struct {
	key string
	at  string
}

// keyNotes is the keys given twice in one object, and unless duplicatesOnly, the keys
// that differ only in case.
func (w *walk) keyNotes(duplicatesOnly bool) []Note {
	notes := []Note{}
	// Each open bracket's keys so far, by their case-folded text; nil for an array.
	var objects []map[string]firstKey
	for index, token := range w.tokens {
		switch {
		case token.is("{"):
			objects = append(objects, map[string]firstKey{})
		case token.is("["):
			objects = append(objects, nil)
		case token.is("}]"):
			if len(objects) > 0 {
				objects = objects[:len(objects)-1]
			}
		case len(objects) > 0 && objects[len(objects)-1] != nil && w.isKey(index):
			note, found := w.seen(objects[len(objects)-1], token)
			if found && (note.Rule == "duplicate-key" || !duplicatesOnly) {
				notes = append(notes, note)
			}
		}
	}
	return notes
}

// seen notes the key token against the keys its object already has: a note when it is
// one of them again, or differs from one only in case.
func (w *walk) seen(keys map[string]firstKey, token token) (Note, bool) {
	key := keyText(token)
	folded := caseFold(key)
	line, column := w.lines.at(token.offset)
	first, found := keys[folded]
	if !found {
		keys[folded] = firstKey{key: key, at: fmt.Sprintf("line %d, column %d", line, column)}
		return Note{}, false
	}
	if first.key == key {
		message := fmt.Sprintf(
			`the key "%s" again (first at %s): a reader keeps one, most often the last, and says nothing`,
			key, first.at,
		)
		return Note{Line: line, Column: column, Severity: "warning", Rule: "duplicate-key", Message: message}, true
	}
	message := fmt.Sprintf(
		`the key "%s" differs from "%s" (at %s) only in case: PowerShell's ConvertFrom-Json refuses that`,
		key, first.key, first.at,
	)
	return Note{Line: line, Column: column, Severity: "warning", Rule: "case-only-key", Message: message}, true
}

// token takes the token at index: makes any repair it needs, and writes what it becomes.
func (w *walk) token(index int) {
	token := w.tokens[index]
	scalar := isScalar(token)
	if len(w.depth) == 0 && (scalar || token.is("{[")) {
		w.startsDocument(token)
	}
	switch token.kind {
	case kindComment:
		w.fix(token, "comment", "removed a comment", "a comment: JSON has none")
		w.write(" ", token) // keeps the tokens either side of it apart
	case kindQuoted:
		w.quoted(token)
	case kindWord:
		w.word(index, token)
	case kindPunct:
		w.punct(index, token)
	default:
		w.write(token.text, token)
	}
	if scalar && len(w.depth) == 0 {
		w.endedLine, _ = w.lines.at(token.offset)
	}
}

func (w *walk) startsDocument(token token) {
	line, _ := w.lines.at(token.offset)
	if w.endedLine == 0 || line != w.endedLine {
		return
	}
	w.fix(
		token,
		"run-together",
		"split documents run together on one line",
		"a second document on the line the one before it ended",
	)
	w.write("\n", token) // so the repaired text is one document to a line
}

func (w *walk) quoted(token token) {
	w.fix(
		token,
		"single-quote",
		"double-quoted a single-quoted string",
		"a single-quoted string: JSON strings take double quotes",
	)
	w.write(doubleQuoted(token.text), token)
}

func (w *walk) word(index int, token token) {
	word := token.text
	switch {
	case len(w.depth) > 0 && w.depth[len(w.depth)-1] == "{" && w.isKey(index):
		w.fix(token, "bare-key", "quoted the key "+word, "the key "+word+" is unquoted")
		w.write(`"`+word+`"`, token) // a word is letters, digits, _, $ and -: nothing to escape
	case literals[word] != "":
		jsonWord := literals[word]
		wrong := word + " is not JSON, which writes " + jsonWord
		w.fix(token, "literal", word+" became "+jsonWord, wrong)
		w.write(jsonWord, token)
	case nonFinite[word]:
		w.fix(token, "non-finite", word+" became null", word+", which JSON cannot hold")
		w.write("null", token)
	default:
		w.write(word, token)
	}
}

func (w *walk) punct(index int, token token) {
	if token.text == "," {
		if next := w.next(index); next == "}" || next == "]" {
			w.fix(token, "trailing-comma", "removed a trailing comma", "a trailing comma")
			return
		}
	}
	w.write(token.text, token)
	switch {
	case token.is("{["):
		w.depth = append(w.depth, token.text)
	case token.is("}]") && len(w.depth) > 0:
		w.depth = w.depth[:len(w.depth)-1]
		if len(w.depth) == 0 {
			w.endedLine, _ = w.lines.at(token.offset)
		}
	}
}

// isKey reports whether the token at index is written as a key: something that can be
// one, with a colon after it.
func (w *walk) isKey(index int) bool {
	return w.tokens[index].isValueKind() && w.next(index) == ":"
}

// next is the next token after index that is not space or a comment, as text; empty at
// the end.
func (w *walk) next(index int) string {
	for _, token := range w.tokens[index+1:] {
		if token.kind != kindSpace && token.kind != kindComment {
			return token.text
		}
	}
	return ""
}

func (w *walk) write(text string, token token) {
	length := token.length
	if text != token.text {
		length = len([]rune(text))
	}
	w.pieces = append(w.pieces, piece{written: text, length: length, token: token})
}

func (w *walk) fix(token token, rule, done, wrong string) {
	line, column := w.lines.at(token.offset)
	w.repairs = append(w.repairs, repair{line: line, column: column, rule: rule, done: done, wrong: wrong})
}

// isScalar reports whether token is a whole value: a string, a number, or a word that is
// one.
func isScalar(token token) bool {
	switch token.kind {
	case kindWord:
		return valueWords[token.text]
	case kindString, kindQuoted, kindNumber:
		return true
	}
	return false
}

// doubleQuoted is a single-quoted string as JSON writes it: \' is a quote, a bare " is
// escaped, and an escape JSON has not got loses its backslash, as JavaScript reads it.
func doubleQuoted(text string) string {
	inside := []rune(text)
	inside = inside[1 : len(inside)-1]
	var written strings.Builder
	written.WriteByte('"')
	for index := 0; index < len(inside); index++ {
		char := inside[index]
		switch {
		case char == '"':
			written.WriteString(`\"`)
		case char == '\\' && index+1 < len(inside):
			index++
			escaped := inside[index]
			if strings.ContainsRune(jsonEscapes, escaped) {
				written.WriteRune('\\')
			}
			written.WriteRune(escaped) // on its own for \' and for an escape JSON has not got
		default:
			written.WriteRune(char)
		}
	}
	written.WriteByte('"')
	return written.String()
}

// keyText is a key as a reader sees it once its quotes and escapes are gone.
func keyText(token token) string {
	written := token.text
	if token.kind == kindQuoted {
		written = doubleQuoted(token.text)
	}
	if token.kind != kindString && token.kind != kindQuoted {
		return written
	}
	read, failed := loads([]rune(written), false)
	if failed != nil {
		return written[1 : len(written)-1]
	}
	if text, ok := read.(string); ok {
		return text
	}
	return written
}
