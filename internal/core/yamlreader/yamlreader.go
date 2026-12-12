// Package yamlreader reads YAML with the standard library alone, as YAML 1.2 reads it.
//
// It reads what people write for configuration and pipelines:
//   - maps and lists, indented (block style) or bracketed ([a, b], {a: 1})
//   - plain, single-quoted and double-quoted strings, over one line or several
//   - | and > blocks, with their chomping (-, +) and indentation indicators
//   - comments
//   - several documents in one stream (---, ...)
//   - anchors and aliases (&base, *base)
//   - << merge keys, which YAML 1.2 dropped but GitLab CI, Compose and most readers keep
//
// What it gives is what JSON holds, in core/value's shape, so the json tools work on it:
// maps with text keys (a yamltext.Ordered, its keys in the order written), lists, strings,
// whole numbers (a json.Number of decimal digits, however they were written), floats,
// booleans and null.
//
// Values are typed by YAML 1.2's core schema, as yq reads them. true, false, null and ~
// are what they say, in lower, title or upper case. Whole numbers are written 12, 0o14 or
// 0xC, and floats 1.5, 1e3, .inf or .nan. Everything else is a string. So yes, on, 12:30
// and 2026-09-24 stay strings, where YAML 1.1 (PyYAML, Ansible) makes a boolean, a number
// and a date of them, and 010 is ten, where 1.1 makes it eight. Terraform's yamldecode
// agrees with neither: it reads yes and on as YAML 1.1 does, and rewrites dates
// (core/yamlcheck).
//
// A key is its text as written, so "1: a" and "0x10: b" have the keys "1" and "0x10". A
// key given twice is warned of, and the last value is kept.
//
// What is refused, with its line and column:
//   - a tag other than the core schema's (!Ref, !reference, !!timestamp), since it means
//     something only to the tool it was written for
//   - a key that is not text (? key, [a, b]: c), or has an anchor or tag
//   - a tab in indentation, and control characters
//   - aliases that stand for more than AliasLimit values (a YAML bomb)
//   - maps and lists nested more than DepthLimit deep
//
// Parse reads a text's documents, and Scan reads them for checking: it never fails, and
// keeps the plain values and where everything was written.
//
// It is the Python ldo's core.yaml_reader, function for function, and positions count
// characters as that does, not bytes. The cases it must meet, with LibreDevOpsHelpers'
// reader, are fakes/sharedcases' yaml-read.json.
package yamlreader

import (
	"sort"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// BOM is the byte order mark a text may start with, which reading drops.
const BOM = "\ufeff"

// AliasLimit is how many values aliases may stand for in one stream, each counted whole.
// Past this a file is a YAML bomb (a billion laughs), or far bigger than it looks.
const AliasLimit = 1_000_000

// DepthLimit is how deep maps and lists may nest, an alias's own nesting included.
const DepthLimit = 100

// The limits as the reader applies them: a test lowers them to reach them.
var (
	aliasLimit = AliasLimit
	depthLimit = DepthLimit
)

// NotYAMLError is YAML that cannot be read: where (Line and Column, from 1), and by which
// rule. It is an Input error: errs.As gives the *errs.Error inside it, with its message
// and hint.
//
// Rule is not-yaml for text that is not YAML, or names what was refused: tab-indent,
// unclosed-quote, control-character, directive, tag, tag-value, complex-key,
// unknown-alias, recursive-alias, alias-limit, too-deep, merge or number. Detail is the
// message without its line and column: what was found, and why.
type NotYAMLError struct {
	Line   int
	Column int
	Rule   string
	Detail string
	input  *errs.Error
}

// Error is the message: what was found, where, and why.
func (e *NotYAMLError) Error() string { return e.input.Message }

// Hint is what to do about it, or empty.
func (e *NotYAMLError) Hint() string { return e.input.Hint }

// Unwrap is the Input error this is, so errs.As and errs.Is answer for it.
func (e *NotYAMLError) Unwrap() error { return e.input }

// Plain is a plain (unquoted) key or value with no tag, as written, and where it starts:
// what readers other than this one may type differently.
type Plain struct {
	Text   string
	Line   int
	Column int
	Key    bool
}

// nowhere is the offset of what was not written: a key's value when it has none.
const nowhere = -1

// written is where a map's key was written, and its value (nowhere when it has none), as
// offsets.
type written struct {
	key   int
	value int
}

// Places is where each key and value in a scanned stream was written, as a line and
// column: for a value inside an alias, where the anchor's node wrote it, and for a key a
// << merged in, where the map it came from wrote it.
//
// A map or list is known by where its first entry is kept, as the Python knows one by its
// id: an alias gives the very map or list its anchor names, so both are placed alike.
type Places struct {
	documents []any
	roots     []int
	maps      map[*yamltext.Pair]map[string]written
	lists     map[*any][]int
	place     func(at int) (line, column int)
}

// At is where the value path names in a document (counted from 0) starts, or with key
// where its key is (an item's place for a list). A value left empty is placed at its key,
// and what is not there at the nearest place that is.
func (p *Places) At(document int, path value.Path, key bool) (line, column int) {
	if document < 0 {
		document += len(p.roots) // counted from the end, as Python's indexes are
	}
	if document < 0 || document >= len(p.roots) || document >= len(p.documents) {
		return 1, 1
	}
	found := p.roots[document]
	container := p.documents[document]
	for number, step := range path {
		last := number == len(path)-1
		found = p.offset(container, step, key && last, found)
		if last {
			break
		}
		inside, there := value.At(container, value.Path{step})
		if !there {
			break
		}
		container = inside
	}
	return p.place(found)
}

// offset is where step of container was written, or near when it is not there.
func (p *Places) offset(container, step any, key bool, near int) int {
	switch found := container.(type) {
	case yamltext.Ordered:
		place, there := p.mapPlaces(found)[stepText(step)]
		if !there {
			return near
		}
		if key || place.value == nowhere {
			return place.key
		}
		return place.value
	case []any:
		index, whole := step.(int)
		if !whole || len(found) == 0 {
			return near
		}
		starts := p.lists[&found[0]]
		if index < 0 {
			index += len(starts)
		}
		if index < 0 || index >= len(starts) {
			return near
		}
		return starts[index]
	}
	return near
}

func (p *Places) mapPlaces(mapping yamltext.Ordered) map[string]written {
	if len(mapping) == 0 {
		return nil
	}
	return p.maps[&mapping[0]]
}

// stepText is a step as a map's key: a number names the key written as that number.
func stepText(step any) string {
	switch found := step.(type) {
	case string:
		return found
	case int:
		return strconv.Itoa(found)
	}
	return ""
}

// Scanned is what reading a stream found, up to its first error: the warnings, every
// plain key and value with no tag, in order, and the error, if there was one (Err: a
// *NotYAMLError, or an Input error for no document); and with no error, the documents and
// where each of their keys and values was written.
type Scanned struct {
	Notes     []jsontext.Note
	Plains    []Plain
	Err       error
	Documents []any
	Places    *Places
}

// Parse is every document in text, read as YAML 1.2, and warnings on them: a key given
// twice, and a %YAML directive for a version other than 1.2.
//
// A byte order mark is dropped, and a line may end CR LF or CR. The error is a
// *NotYAMLError saying where the text cannot be read, or an Input error when it holds no
// document.
func Parse(text string) (jsontext.Parsed, error) {
	reading, err := newReader(normalised(text), nil)
	if err != nil {
		return jsontext.Parsed{}, err
	}
	documents, refused := reading.documents()
	if refused != nil {
		return jsontext.Parsed{}, refused
	}
	if len(documents) == 0 {
		return jsontext.Parsed{}, noDocument()
	}
	return jsontext.Parsed{Documents: documents, Notes: reading.notes}, nil
}

// Scan reads text as Parse does, for checking it: never failing for what is wrong with
// it, but giving the error (a *NotYAMLError, or an Input error for no document) with all
// found before it, and keeping every plain key and value.
func Scan(text string) Scanned {
	plains := map[int]seen{}
	reading, err := newReader(normalised(text), plains)
	if err != nil { // empty, or a control character, found before reading
		return Scanned{Notes: []jsontext.Note{}, Plains: []Plain{}, Err: err, Documents: []any{}}
	}
	var failed error
	documents, refused := reading.documents()
	if refused != nil {
		failed = refused
	} else if len(documents) == 0 {
		failed = noDocument()
	}
	found := reading.plainsFound(plains)
	if failed != nil {
		return Scanned{Notes: reading.notes, Plains: found, Err: failed, Documents: []any{}}
	}
	return Scanned{Notes: reading.notes, Plains: found, Documents: documents, Places: reading.places(documents)}
}

// plainsFound is every plain key and value kept, in the order written.
func (r *reader) plainsFound(plains map[int]seen) []Plain {
	offsets := make([]int, 0, len(plains))
	for at := range plains {
		offsets = append(offsets, at)
	}
	sort.Ints(offsets)
	found := make([]Plain, 0, len(offsets))
	for _, at := range offsets {
		line, column := r.place(at)
		found = append(found, Plain{Text: plains[at].text, Line: line, Column: column, Key: plains[at].key})
	}
	return found
}

// normalised is text with no byte order mark, and every line ending a line feed.
func normalised(text string) string {
	text = strings.TrimPrefix(text, BOM)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func noDocument() error {
	return errs.Inputf("the input holds no document, only comments")
}

// CoreValue is what YAML 1.2's core schema makes of text written plain: null, a boolean,
// a whole number, a float, or (anything else) the text itself. A whole number of more
// digits than can be written out is ErrTooLong.
func CoreValue(text string) (any, error) {
	_, found, err := core(text)
	return found, err
}
