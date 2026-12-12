package yamlreader

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Properties, aliases and types -----------------------------------------------------------

// properties is the anchor and tag written here, in either order; else held, those
// written alone on the line before for this node.
func (r *reader) properties(held *props) *props {
	start := r.pos
	anchor, tag := "", ""
	for r.peek(0) == '&' || r.peek(0) == '!' {
		switch {
		case r.peek(0) == '&' && anchor == "":
			anchor = r.anchor()
		case r.peek(0) == '!' && tag == "":
			tag = r.tag()
		default:
			panic(r.fail("not-yaml", "not YAML: a second anchor or tag for one value"))
		}
		r.skipSpaces()
	}
	if anchor == "" && tag == "" {
		return held
	}
	if held != nil {
		panic(r.fail("not-yaml", "not YAML: a second anchor or tag for one value", atOffset(start)))
	}
	if anchor != "" {
		r.open[anchor] = true
	}
	return &props{anchor, tag, start}
}

func (r *reader) anchor() string {
	at := r.pos
	r.pos++
	name := r.name()
	if name == "" {
		panic(r.fail("not-yaml", "not YAML: an & with no name after it", atOffset(at)))
	}
	return name
}

func (r *reader) tag() string {
	at := r.pos
	var tag string
	if r.char(at+1) == '<' {
		tag = r.verbatimTag()
	} else {
		r.pos = r.tagEnd(at)
		tag = string(r.text[at:r.pos])
	}
	if !coreTags[tag] {
		older := strings.HasPrefix(tag, "!!")
		reason, advice := "YAML 1.2's core schema has no such type", tagHint
		if older {
			reason, advice = "YAML 1.1 had that type, but 1.2's core schema has not", ""
		}
		panic(r.fail("tag", "the tag "+tag, atOffset(at), because(reason), withHint(advice)))
	}
	return tag
}

// verbatimTag is a tag written !<...>, as its short form when it is the core schema's.
func (r *reader) verbatimTag() string {
	at := r.pos
	closing := r.find('>', at)
	lineEnd := r.find('\n', at)
	if closing < 0 || (0 <= lineEnd && lineEnd < closing) {
		panic(r.fail("not-yaml", "not YAML: a !< tag with no > to close it"))
	}
	name := string(r.text[at+2 : closing])
	r.pos = closing + 1
	if short, core := strings.CutPrefix(name, corePrefix); core {
		return "!!" + short
	}
	return "!<" + name + ">"
}

func (r *reader) aliasWith(given *props) any {
	if given != nil {
		panic(r.fail("not-yaml", "not YAML: an alias with an anchor or tag of its own"))
	}
	return r.alias()
}

func (r *reader) alias() any {
	at := r.pos
	r.pos++
	name := r.name()
	if name == "" {
		panic(r.fail("not-yaml", "not YAML: a * with no name after it", atOffset(at)))
	}
	if r.open[name] {
		panic(r.fail("recursive-alias", "the alias *"+name, atOffset(at), because("it is inside what it names")))
	}
	found, known := r.anchors[name]
	if !known {
		panic(r.fail("unknown-alias", "the alias *"+name, atOffset(at), because("no &"+name+" comes before it")))
	}
	r.count(found, at)
	return found
}

// count counts what an alias stands for against the limits.
func (r *reader) count(found any, at int) {
	measured := r.measure(found)
	r.expanded += measured.size
	if r.expanded > aliasLimit {
		panic(r.fail(
			"alias-limit",
			"an alias",
			atOffset(at),
			because("aliases here stand for more than "+grouped(aliasLimit)+" values"),
			withHint("this is a YAML bomb (a billion laughs), or a file far bigger than it looks"),
		))
	}
	if r.depth+measured.depth > depthLimit {
		panic(r.fail("too-deep", tooDeep(), atOffset(at)))
	}
}

// grouped is number with a comma between each three of its digits: 1,000,000.
func grouped(number int) string {
	digits := strconv.Itoa(number)
	sign := ""
	if number < 0 {
		sign, digits = "-", digits[1:]
	}
	var text strings.Builder
	for index, digit := range digits {
		if index > 0 && (len(digits)-index)%3 == 0 {
			text.WriteByte(',')
		}
		text.WriteRune(digit)
	}
	return sign + text.String()
}

// measure is how many values found holds, itself included, and how deep it nests. A map
// or list is measured once, however many aliases name it.
func (r *reader) measure(found any) measure {
	switch collection := found.(type) {
	case yamltext.Ordered:
		if len(collection) == 0 {
			return measure{1, 1}
		}
		if known, measured := r.measuredMaps[&collection[0]]; measured {
			return known
		}
		total := measure{1, 0}
		for _, pair := range collection {
			total = total.with(r.measure(pair.Value))
		}
		total.depth++
		r.measuredMaps[&collection[0]] = total
		return total
	case []any:
		if len(collection) == 0 {
			return measure{1, 1}
		}
		if known, measured := r.measuredLists[&collection[0]]; measured {
			return known
		}
		total := measure{1, 0}
		for _, item := range collection {
			total = total.with(r.measure(item))
		}
		total.depth++
		r.measuredLists[&collection[0]] = total
		return total
	}
	return measure{1, 0}
}

// with is a collection's measure so far with one more child in it.
func (m measure) with(child measure) measure {
	return measure{m.size + child.size, max(m.depth, child.depth)}
}

// finish is node as a value: a scalar typed (by its tag, or by the core schema when
// plain), a collection checked against its tag, and its anchor set.
func (r *reader) finish(given *props, node any) any {
	var found any
	if written, isScalar := node.(scalar); isScalar {
		found = r.scalarValue(written, given)
	} else {
		found = r.collectionValue(node, given)
	}
	if given != nil && given.anchor != "" {
		r.anchors[given.anchor] = found
		delete(r.open, given.anchor)
	}
	return found
}

func (r *reader) collectionValue(node any, given *props) any {
	tag := ""
	if given != nil {
		tag = given.tag
	}
	_, isMap := node.(yamltext.Ordered)
	if tag == "" || tag == "!" || (tag == "!!map" && isMap) || (tag == "!!seq" && !isMap) {
		return node
	}
	kind := "list"
	if isMap {
		kind = "map"
	}
	// A tag is given with the properties, so there is a place to point at.
	panic(r.fail("tag-value", "the tag "+tag+" on a "+kind, atOffset(given.at)))
}

func (r *reader) scalarValue(written scalar, given *props) any {
	tag := ""
	if given != nil {
		tag = given.tag
	}
	if tag == "!" || tag == "!!str" || (tag == "" && !written.plain) {
		return written.text
	}
	kind, found, err := core(written.text)
	if errors.Is(err, ErrTooLong) {
		panic(r.fail("number", "a number of more than "+strconv.Itoa(maxDigits)+" digits", atOffset(written.at)))
	}
	if given == nil || tag == "" {
		r.seen(written.text, written.at, false)
		return found
	}
	// An empty value has no place of its own, so an error about one points at its tag.
	shown, at := "nothing", given.at
	if written.text != "" {
		shown, at = written.shown(), written.at
	}
	wanted, typed := tagKinds[tag]
	if !typed {
		panic(r.fail("tag-value", "the tag "+tag+" on "+shown, atOffset(at)))
	}
	if !slices.Contains(wanted.kinds, kind) {
		panic(r.fail("tag-value", "the tag "+tag+" on "+shown, atOffset(at), because("that is not "+wanted.name)))
	}
	if tag == "!!float" {
		return asFloat(found)
	}
	return found
}

// merged is the maps a << merges in: one, or a list of them.
func (r *reader) merged(found any, at int) []yamltext.Ordered {
	listed, isList := found.([]any)
	if !isList {
		listed = []any{found}
	}
	sources := make([]yamltext.Ordered, 0, len(listed))
	for _, source := range listed {
		mapping, isMap := source.(yamltext.Ordered)
		if !isMap {
			panic(r.fail("merge", "a <<", atOffset(at), because("it merges in a map or a list of maps, nothing else")))
		}
		sources = append(sources, mapping)
	}
	return sources
}

// duplicate warns of key given again at at, first given at first.
func (r *reader) duplicate(key string, first, at int) {
	line, column := r.place(first)
	r.note(
		at,
		"warning",
		"duplicate-key",
		`the key "`+key+`" again (first at line `+strconv.Itoa(line)+", column "+strconv.Itoa(column)+
			"): YAML forbids it, and readers keep the last, as this does, or refuse the file",
	)
}
