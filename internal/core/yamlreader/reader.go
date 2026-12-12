package yamlreader

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// scalar is a scalar as written, before it is typed: plain text is typed by the core
// schema, and quoted text and blocks are strings. lone is its characters when one is a
// surrogate with no other half, which text cannot hold.
type scalar struct {
	text  string
	plain bool
	at    int
	lone  []rune
}

// shown is the scalar's text as Python's repr writes it.
func (s scalar) shown() string {
	if s.lone != nil {
		return repr(s.lone)
	}
	return repr([]rune(s.text))
}

// props is a node's anchor and tag (either may be empty), and where they were written.
type props struct {
	anchor string
	tag    string
	at     int
}

// seen is a plain key or value kept when checking: its text, and whether it is a key.
type seen struct {
	text string
	key  bool
}

// measure is an aliased value's size (how many values it holds, itself included) and how
// deep it nests.
type measure struct {
	size  int
	depth int
}

// entry is one entry of a map as it is read: its key and value, or for a << merge the
// maps it names, and where the key and the value were written.
type entry struct {
	key     string
	merge   bool
	value   any
	sources []yamltext.Ordered
	at      int
	valueAt int
}

// entries is a map as it is read: its entries in order, and the << merges among them.
type entries struct {
	reader  *reader
	entries []entry
	first   map[string]int
}

func newEntries(reading *reader) *entries {
	return &entries{reader: reading, first: map[string]int{}}
}

// add adds key (written at at, its value at valueAt, or nowhere when it has none),
// warning when it was given before.
func (e *entries) add(key string, plain bool, found any, at, valueAt int) {
	if first, given := e.first[key]; given {
		e.reader.duplicate(key, first, at)
	} else {
		e.first[key] = at
	}
	if plain && key == "<<" {
		e.entries = append(e.entries, entry{merge: true, sources: e.reader.merged(found, at), at: at, valueAt: valueAt})
	} else {
		e.entries = append(e.entries, entry{key: key, value: found, at: at, valueAt: valueAt})
	}
}

// build is the map. A << merge puts the keys of the maps it names where it stands, but
// not a key the map sets itself, wherever that is, nor one an earlier merge gave: the
// first map named wins.
func (e *entries) build() yamltext.Ordered {
	own := map[string]bool{}
	for _, found := range e.entries {
		if !found.merge {
			own[found.key] = true
		}
	}
	building := &built{mapping: yamltext.Ordered{}, index: map[string]int{}, places: map[string]written{}}
	for _, found := range e.entries {
		if !found.merge {
			building.set(found.key, found.value, written{found.at, found.valueAt})
		} else {
			e.merge(found.sources, own, building, found.at)
		}
	}
	// No room to grow in: an alias gives this very map, and two holders adding a key
	// each must not write over one another.
	mapping := building.mapping[:len(building.mapping):len(building.mapping)]
	e.reader.placedMap(mapping, building.places)
	return mapping
}

func (e *entries) merge(sources []yamltext.Ordered, own map[string]bool, building *built, at int) {
	for _, source := range sources {
		places := e.reader.mapPlaces(source)
		for _, pair := range source {
			if own[pair.Key] || building.has(pair.Key) {
				continue
			}
			place, placed := places[pair.Key]
			if !placed {
				place = written{at, nowhere}
			}
			building.set(pair.Key, pair.Value, place)
		}
	}
}

// built is a map being built: its keys in the order first given, each holding the value
// and the place last given for it, as a Python dict keeps them.
type built struct {
	mapping yamltext.Ordered
	index   map[string]int
	places  map[string]written
}

func (b *built) has(key string) bool {
	_, found := b.index[key]
	return found
}

func (b *built) set(key string, found any, place written) {
	if index, given := b.index[key]; given {
		b.mapping[index].Value = found
	} else {
		b.index[key] = len(b.mapping)
		b.mapping = append(b.mapping, yamltext.Pair{Key: key, Value: found})
	}
	b.places[key] = place
}

// reader is one pass over a YAML stream, by recursive descent: pos is how far it has
// read, in characters.
//
// parent throughout is the indent of the map or list a node is in (-1 at the top): its
// lines below its first must be indented more than that.
//
// What cannot be read is refused by a panic holding a *NotYAMLError, which documents
// turns back into an error: the Python raises it from as deep.
type reader struct {
	text  []rune
	pos   int
	notes []jsontext.Note
	// Each plain key and value with no tag, by where it starts, when checking (Scan).
	plains map[int]seen
	// Where each map's keys and values, each list's items and each document start, by the
	// map or list, when checking: the offsets each holds are its entries' own.
	maps  map[*yamltext.Pair]map[string]written
	lists map[*any][]int
	roots []int
	// Where the node the last value or below read starts, or nowhere when it was empty.
	start   int
	starts  []int
	anchors map[string]any
	open    map[string]bool // anchors whose node is still being read
	// An aliased value's size and depth, by the map or list.
	measuredMaps  map[*yamltext.Pair]measure
	measuredLists map[*any]measure
	expanded      int
	depth         int
}

// newReader is a reader of text, keeping plain keys and values in plains when it is
// given. The error is an Input error for an empty text, or a *NotYAMLError for a control
// character in it.
func newReader(text string, plains map[int]seen) (*reader, error) {
	if strings.Trim(text, " \t\n") == "" {
		return nil, errs.Inputf("the input is empty")
	}
	reading := &reader{
		text:          []rune(text),
		notes:         []jsontext.Note{},
		plains:        plains,
		maps:          map[*yamltext.Pair]map[string]written{},
		lists:         map[*any][]int{},
		start:         nowhere,
		starts:        []int{0},
		anchors:       map[string]any{},
		open:          map[string]bool{},
		measuredMaps:  map[*yamltext.Pair]measure{},
		measuredLists: map[*any]measure{},
	}
	for at, char := range reading.text {
		if char == '\n' {
			reading.starts = append(reading.starts, at+1)
		}
	}
	for at, char := range reading.text {
		if unprintable(char) {
			return nil, reading.fail(
				"control-character",
				fmt.Sprintf("not YAML: a control character (U+%04X)", char),
				atOffset(at),
				because("YAML allows none in a file"),
				withHint("write it inside double quotes as an escape, such as \\u0007"),
			)
		}
	}
	return reading, nil
}

// unprintable reports whether char is what YAML allows nowhere in a file: control
// characters but tab and line breaks (NEL, U+0085, is allowed), DEL, lone surrogates,
// and the non-characters U+FFFE and U+FFFF.
func unprintable(char rune) bool {
	switch {
	case char <= 0x08, char == 0x0b, char == 0x0c, char >= 0x0e && char <= 0x1f:
		return true
	case char >= 0x7f && char <= 0x84, char >= 0x86 && char <= 0x9f:
		return true
	case char >= 0xd800 && char <= 0xdfff, char == 0xfffe, char == 0xffff:
		return true
	}
	return false
}

// The stream ------------------------------------------------------------------------------

// documents is every document in the stream, in order, or the error for what in it
// cannot be read.
func (r *reader) documents() (found []any, err error) {
	defer func() {
		raised := recover()
		if raised == nil {
			return
		}
		refusal, refused := raised.(*NotYAMLError)
		if !refused {
			panic(raised)
		}
		found, err = nil, refusal
	}()
	return r.read(), nil
}

// read is every document in the stream, in order.
func (r *reader) read() []any {
	documents := []any{}
	for r.nextContent(false) {
		if r.marker() == "..." {
			r.documentEnd()
			continue
		}
		documents = append(documents, r.document())
	}
	return documents
}

func (r *reader) document() any {
	r.anchors = map[string]any{}
	start := r.pos
	var found any
	if r.directives() || r.marker() == "---" {
		if r.marker() != "---" {
			panic(r.fail("not-yaml", "not YAML: directives with no --- after them"))
		}
		start = r.pos // the ---, unless a value follows it
		r.pos += 3
		found = r.value(-1, true, false)
		if r.start != nowhere {
			start = r.start
		}
	} else {
		found = r.node(-1, true, false, nil)
	}
	r.roots = append(r.roots, start)
	if r.nextContent(false) && r.marker() != "---" {
		if r.marker() != "..." {
			panic(r.fail(
				"not-yaml",
				"not YAML: more after the document has ended",
				because("a stream starts each document after the first with ---"),
			))
		}
		r.documentEnd()
	}
	return found
}

func (r *reader) documentEnd() {
	r.pos += 3
	if !r.lineEnds() {
		panic(r.fail("not-yaml", "not YAML: more on the line after ..."))
	}
}

// directives reads the % lines that may start a document; whether there were any.
func (r *reader) directives() bool {
	found := false
	for r.peek(0) == '%' && r.column() == 0 {
		r.directive()
		found = true
		if !r.nextContent(false) {
			panic(r.fail("not-yaml", "not YAML: directives with no document after them"))
		}
	}
	return found
}

func (r *reader) directive() {
	start := r.pos
	end := r.lineEnd(start)
	version := directiveForm.FindStringSubmatch(string(r.text[start:end]))
	if version == nil {
		name := string(r.text[start:r.directiveNameEnd(start)])
		panic(r.fail("directive", "the directive "+name, because("only %YAML is read"), atOffset(start)))
	}
	if version[1] != "1.2" {
		r.note(
			start,
			"warning",
			"yaml-version",
			"a %YAML "+version[1]+" directive, but this reads YAML 1.2, where yes "+
				"and on are strings and 010 is ten",
		)
	}
	r.pos = end
}

// Block nodes -----------------------------------------------------------------------------

// value is the node after a key's colon, an item's dash or ---: on the same line, or on
// the lines below if they are indented more than parent; null if neither.
func (r *reader) value(parent int, compact, inMap bool) any {
	if r.lineEnds() {
		return r.below(parent, inMap, nil)
	}
	start := r.pos
	found := r.node(parent, compact, inMap, nil)
	r.start = start // after reading, as the nodes inside set it too
	return found
}

// below is the node on the lines below, if indented more than parent. A key's value may
// also be a list at the key's own indent (inMap), as YAML allows. held is an anchor or
// tag written alone on the line before, for this node.
func (r *reader) below(parent int, inMap bool, held *props) any {
	start := nowhere
	var found any
	switch {
	case !r.nextContent(false) || r.marker() != "":
		found = r.finish(held, scalar{text: "", plain: true, at: r.pos})
	case r.column() > parent:
		start = r.pos
		found = r.node(parent, true, false, held)
	case r.column() == parent && inMap && r.atDash():
		start = r.pos
		found = r.finish(held, r.blockSequence(r.column(), true))
	default:
		found = r.finish(held, scalar{text: "", plain: true, at: r.pos})
	}
	r.start = start
	return found
}

// node is the node whose first character is here. compact lets a map or list start on
// this line, as at the start of a line or after a dash.
func (r *reader) node(parent int, compact, inMap bool, held *props) any {
	column := r.column()
	if compact && r.atDash() {
		return r.finish(held, r.blockSequence(column, false))
	}
	if compact && (r.keyAhead() || r.explicitKeyHere()) {
		return r.finish(held, r.blockMapping(column))
	}
	given := r.properties(held)
	if given != held && r.lineEnds() {
		return r.below(parent, inMap, given)
	}
	return r.inline(parent, compact, given)
}

// inline is a node that starts on this line and is not a map or list in block style: a
// scalar, a block, a flow collection or an alias.
func (r *reader) inline(parent int, compact bool, given *props) any {
	start := r.pos
	r.refuseCollection(compact)
	char := r.peek(0)
	if char == '*' {
		found := r.aliasWith(given)
		r.lineDone("an alias", start)
		return found
	}
	if char == '|' || char == '>' {
		return r.finish(given, r.blockScalar(parent))
	}
	return r.finish(given, r.blockFlowOrScalar(parent, start))
}

// refuseCollection refuses a map or list in block style where one cannot start.
func (r *reader) refuseCollection(compact bool) {
	if r.keyAhead() {
		if compact {
			panic(r.fail("complex-key", "an anchor or tag on a key", because(keyWhy)))
		}
		panic(r.fail(
			"not-yaml",
			"not YAML: a map starting on the line of its key",
			because("start it on the next line, indented"),
		))
	}
	if r.atDash() {
		panic(r.fail(
			"not-yaml",
			"not YAML: a list starting on the line of its key",
			because("start it on the next line"),
		))
	}
}

// blockFlowOrScalar is a flow collection, or the scalar here as written.
func (r *reader) blockFlowOrScalar(parent, start int) any {
	char := r.peek(0)
	if char == '[' || char == '{' {
		collection := r.flowCollection()
		r.lineDone("a list or map", start)
		return collection
	}
	if char == '"' || char == '\'' {
		found := r.quotedScalar(start)
		r.lineDone("a quoted string", start)
		return found
	}
	r.refuseExplicitKey()
	return scalar{text: r.plain(parent, false), plain: true, at: start}
}

// lineDone is called after a node in block style: nothing but a comment may follow on
// its line.
func (r *reader) lineDone(what string, start int) {
	if r.lineEnds() {
		return
	}
	if r.peek(0) == ':' {
		panic(r.fail("complex-key", what+" as a key", atOffset(start), because(keyWhy)))
	}
	panic(r.fail("not-yaml", "not YAML: more on the line after a complete value"))
}

func (r *reader) blockMapping(indent int) yamltext.Ordered {
	found := newEntries(r)
	r.enter()
	for {
		at := r.pos
		var (
			key   string
			plain bool
			held  any
		)
		if r.explicitKeyHere() {
			key, plain, held = r.explicitEntry(indent)
		} else {
			r.refuseNonKey()
			key, plain = r.blockKey()
			held = r.value(indent, false, true)
		}
		found.add(key, plain, held, at, r.start)
		if !r.nextAt(indent) {
			break
		}
	}
	r.depth--
	return found.build()
}

// blockKey is a key and its colon, already known to be here: the key's text, and whether
// it was plain (only a plain << merges).
func (r *reader) blockKey() (string, bool) {
	var (
		key   string
		plain bool
	)
	if char := r.peek(0); char == '"' || char == '\'' {
		key, plain = r.quoted(), false
	} else {
		end := r.plainEnd(r.pos, false)
		key, plain = strings.TrimRight(string(r.text[r.pos:end]), " \t"), true
		r.seen(key, r.pos, true)
		r.pos = end
	}
	r.skipSpaces()
	r.pos++ // the colon
	return key, plain
}

func (r *reader) explicitKeyHere() bool {
	return r.peek(0) == '?' && afterIndicator(r.peek(1))
}

// explicitEntry is "? key" and, on a line of its own at the same indent, ": value": how
// YAML writes a key over several lines. The key must still be text.
func (r *reader) explicitEntry(indent int) (string, bool, any) {
	question := r.pos
	r.pos++
	key, plain := r.explicitKey(indent, question)
	r.start = nowhere // until a value is read
	if !r.nextContent(false) || r.marker() != "" || r.column() != indent {
		return key, plain, nil
	}
	if !r.colonAt(r.pos) {
		return key, plain, nil
	}
	r.pos++
	return key, plain, r.value(indent, true, true)
}

// explicitKey is the text of an explicit key: plain, quoted or a block, on its line or
// below. question is where its ? is.
func (r *reader) explicitKey(indent, question int) (string, bool) {
	if r.lineEnds() && (!r.nextContent(false) || r.marker() != "" || r.column() <= indent) {
		panic(r.fail(noKeyRule, noKey, atOffset(question), because(keyWhy)))
	}
	start := r.pos
	char := r.peek(0)
	if _, refused := notKeys[char]; refused || r.atDash() || r.keyAhead() {
		panic(r.fail("complex-key", "an explicit key (?) that is not text", because(keyWhy)))
	}
	var (
		key   string
		plain bool
	)
	switch char {
	case '"', '\'':
		key, plain = r.quoted(), false
	case '|', '>':
		key, plain = r.blockScalar(indent).text, false
	default:
		key, plain = r.plain(indent, false), true
		r.seen(key, start, true)
	}
	r.lineDone("an explicit key", start)
	return key, plain
}

func (r *reader) refuseNonKey() {
	if r.keyAhead() {
		return
	}
	if r.atDash() {
		panic(r.fail("not-yaml", "not YAML: a list item among the keys of a map"))
	}
	if refused, found := notKeys[r.peek(0)]; found {
		panic(r.fail("complex-key", refused, because(keyWhy)))
	}
	panic(r.fail("not-yaml", "not YAML: a line in a map with no key: on it"))
}

// blockSequence is a list in block style at indent. inMap: it is a key's value at the
// key's own indent, so a line there with no dash is the map's next key.
func (r *reader) blockSequence(indent int, inMap bool) []any {
	items := []any{}
	starts := []int{}
	r.enter()
	for {
		dash := r.pos
		r.pos++
		items = append(items, r.value(indent, true, false))
		if r.start == nowhere {
			starts = append(starts, dash)
		} else {
			starts = append(starts, r.start)
		}
		if !r.nextAt(indent) {
			break
		}
		if !r.atDash() {
			if inMap {
				break
			}
			panic(r.fail("not-yaml", "not YAML: a line among a list's items with no -"))
		}
	}
	r.depth--
	return r.placedList(items, starts)
}

// nextAt is called after an entry or item: whether the next is at indent. Less indented
// means the map or list has ended; more lines up with nothing.
func (r *reader) nextAt(indent int) bool {
	if !r.nextContent(false) || r.marker() != "" {
		return false
	}
	column := r.column()
	if column > indent {
		panic(r.fail(
			"not-yaml",
			"not YAML: indented "+strconv.Itoa(column)+" spaces",
			because("that lines up with nothing above it"),
		))
	}
	return column == indent
}

func (r *reader) enter() {
	r.depth++
	if r.depth > depthLimit {
		panic(r.fail("too-deep", tooDeep()))
	}
}

func tooDeep() string {
	return "maps and lists nested more than " + strconv.Itoa(depthLimit) + " deep"
}
