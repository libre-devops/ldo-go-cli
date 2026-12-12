package jsontext

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// Places is where each key and value of valid JSON text starts, to place what is said of
// one. A byte order mark is not counted, as Check counts none.
type Places struct {
	found map[string]place
	lines lines
}

// place is where a key and its value start, as offsets in characters: for a list's item
// or a document, both are its own.
type place struct {
	key   int
	value int
}

// NewPlaces finds the places in text. The text is taken to be valid JSON: the error is
// for text in which a key cannot be read as JSON, or a bracket closes nothing, and text
// that is wrong in other ways gives places that mean little.
func NewPlaces(text string) (*Places, error) {
	walked := newWalk([]rune(strings.TrimPrefix(text, BOM)))
	found, err := findPlaces(walked.tokens, walked.lines)
	if err != nil {
		return nil, err
	}
	return &Places{found: found, lines: walked.lines}, nil
}

// At is the line and column (from 1) of the value at path (keys and item numbers) in
// the text's document numbered document (from 0), or with key of its key, and whether
// the text has that path. A list item's key is the item.
func (p *Places) At(path value.Path, key bool, document int) (int, int, bool) {
	at, ok := p.found[placeKey(document, path)]
	if !ok {
		return 0, 0, false
	}
	offset := at.value
	if key {
		offset = at.key
	}
	line, column := p.lines.at(offset)
	return line, column, true
}

// placeKey is a document's number and a path in it as text no other pair gives, to key
// the places by: the Python keys them by the pair itself, which a Go map cannot.
func placeKey(document int, path value.Path) string {
	var key strings.Builder
	key.WriteString(documentKey(document))
	for _, step := range path {
		key.WriteString(stepKey(step))
	}
	return key.String()
}

// documentKey is how the key of every place in a document starts.
func documentKey(document int) string {
	return strconv.Itoa(document) + ":"
}

// stepKey is a step of a path as text no other step gives, whatever follows it: an item's
// number, or a key with its length before it.
func stepKey(step any) string {
	switch held := step.(type) {
	case int:
		return "#" + strconv.Itoa(held) + "/"
	case string:
		return "$" + strconv.Itoa(len(held)) + ":" + held + "/"
	}
	return "?/" // neither a key nor an item's number: no place has such a step
}

// opened is an object or array being read: where it is, and what of it has been read.
type opened struct {
	// at is the key of this place (placeKey), which starts the key of every place in it.
	// Keeping that, and not the path, keeps a document nested thousands deep from
	// holding a path for every level.
	at string
	// lost is whether no path can name this place: a key that is not text or a whole
	// number, which only text that is not JSON has, is under it or above it.
	lost     bool
	isObject bool
	items    int
	// key is the key read and not yet used, as a step of a path; nil when there is none.
	key     any
	keyLost bool
	keyAt   int
}

// placeFinder finds where each key and value in valid JSON starts, by document and path.
// A key given twice is placed where it was given last, as the value read is the last.
type placeFinder struct {
	found    map[string]place
	open     []*opened
	document int
	lines    lines
}

func findPlaces(tokens []token, lines lines) (map[string]place, error) {
	finder := &placeFinder{found: map[string]place{}, document: -1, lines: lines}
	for _, token := range tokens {
		if token.kind == kindSpace || token.text == ":" || token.text == "," {
			continue
		}
		if err := finder.token(token); err != nil {
			return nil, err
		}
	}
	return finder.found, nil
}

func (f *placeFinder) token(token token) error {
	if token.text == "}" || token.text == "]" {
		if len(f.open) == 0 {
			return f.notJSON(token, 0, "nothing is open for this to close")
		}
		f.open = f.open[:len(f.open)-1]
		return nil
	}
	var inside *opened
	if len(f.open) > 0 {
		inside = f.open[len(f.open)-1]
	}
	if inside != nil && inside.isObject && inside.key == nil {
		return f.key(inside, token)
	}
	at, lost, keyAt := f.valueAt(inside, token.offset)
	if !lost {
		f.found[at] = place{key: keyAt, value: token.offset}
	}
	if token.text == "{" || token.text == "[" {
		f.open = append(f.open, &opened{at: at, lost: lost, isObject: token.text == "{"})
	}
	return nil
}

// key reads the token as the next key of the object inside.
func (f *placeFinder) key(inside *opened, token token) error {
	read, failed := loads([]rune(token.text), false)
	if failed != nil {
		return f.notJSON(token, failed.position, failed.message)
	}
	inside.key, inside.keyLost = keyStep(read)
	inside.keyAt = token.offset
	return nil
}

// notJSON is the error for a token that stops the text being JSON, placed at offset
// inside it.
func (f *placeFinder) notJSON(token token, offset int, message string) error {
	line, column := f.lines.at(token.offset + min(offset, max(token.length-1, 0)))
	return errs.Inputf("not JSON: %s at line %d, column %d", message, line, column)
}

// valueAt is the key of the place of the value that starts at offset, whether no path
// can name it, and where its key starts.
func (f *placeFinder) valueAt(inside *opened, offset int) (string, bool, int) {
	if inside == nil {
		f.document++
		return documentKey(f.document), false, offset
	}
	if inside.key != nil {
		at, lost, keyAt := inside.at+stepKey(inside.key), inside.lost || inside.keyLost, inside.keyAt
		inside.key, inside.keyLost = nil, false
		return at, lost, keyAt
	}
	inside.items++
	return inside.at + stepKey(inside.items-1), inside.lost, offset
}

// keyStep is what was read where a key should be, as a step of a path, and whether no
// path can name it. Valid JSON has only text there. Python keys its places by tuples, in
// which true is 1 and 2.0 is 2, so a path finds those as numbers; null is no key at all,
// and any other number is one no path names.
func keyStep(read any) (any, bool) {
	switch key := read.(type) {
	case nil:
		return nil, false
	case string:
		return key, false
	case bool:
		if key {
			return 1, false
		}
		return 0, false
	case json.Number:
		if whole, ok := value.Int(key); ok {
			return whole, false
		}
	case float64:
		if key == math.Trunc(key) && key >= -(1<<63) && key < 1<<63 {
			if whole := int64(key); int64(int(whole)) == whole {
				return int(whole), false
			}
		}
	}
	return unnamed{}, true
}

// unnamed stands for a key that no path can name.
type unnamed struct{}
