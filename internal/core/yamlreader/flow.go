package yamlreader

import "github.com/libre-devops/ldo-go-cli/internal/core/yamltext"

// flowNode is a node read inside [ ] or { }, and what it gives as a key: its text (key,
// with isKey) when it is plain or quoted text with no anchor or tag, else why it cannot
// be one. jsonLike (quoted, or a collection) lets a ':' follow it with no space.
type flowNode struct {
	value    any
	key      string
	isKey    bool
	plain    bool
	jsonLike bool
	why      string
	explicit bool
	at       int // where a scalar starts
}

// Flow collections ------------------------------------------------------------------------

func (r *reader) flowCollection() any {
	start := r.pos
	r.enter()
	r.pos++
	var collection any
	if r.text[start] == '[' {
		collection = r.flowSequence(start)
	} else {
		collection = r.flowMapping(start)
	}
	r.depth--
	return collection
}

func (r *reader) flowSequence(start int) []any {
	items := []any{}
	starts := []int{}
	for r.flowMore(start, ']') {
		at := r.pos
		node := r.flowNode(start, ']')
		switch {
		case r.flowColon(node, start, ']'):
			key := r.flowKey(node, at)
			r.pos++
			items = append(items, r.pair(key, r.flowValue(start, ']'), at))
		case node.explicit:
			r.start = nowhere
			items = append(items, r.pair(r.flowKey(node, at), nil, at))
		default:
			items = append(items, node.value)
		}
		starts = append(starts, at)
		r.flowSeparator(start, ']')
	}
	return r.placedList(items, starts)
}

// pair is a single key and value in a flow list, [a: 1]: a map of its own.
func (r *reader) pair(key string, found any, at int) yamltext.Ordered {
	pair := yamltext.Ordered{{Key: key, Value: found}}
	r.placedMap(pair, map[string]written{key: {at, r.start}})
	return pair
}

func (r *reader) flowMapping(start int) yamltext.Ordered {
	found := newEntries(r)
	for r.flowMore(start, '}') {
		at := r.pos
		node := r.flowNode(start, '}')
		key := r.flowKey(node, at)
		var held any
		r.start = nowhere
		if r.flowColon(node, start, '}') {
			r.pos++
			held = r.flowValue(start, '}')
		}
		found.add(key, node.plain, held, at, r.start)
		r.flowSeparator(start, '}')
	}
	return found.build()
}

// flowMore is whether another entry follows, past spaces and comments; false once
// closing is read.
func (r *reader) flowMore(start int, closing rune) bool {
	r.flowSpace(start, closing)
	if r.peek(0) == closing {
		r.pos++
		return false
	}
	return true
}

func (r *reader) flowSeparator(start int, closing rune) {
	r.flowSpace(start, closing)
	if r.peek(0) == ',' {
		r.pos++
	} else if r.peek(0) != closing {
		panic(r.fail("not-yaml", "not YAML: no , or "+string(closing)+" after a value"))
	}
}

func (r *reader) flowSpace(start int, closing rune) {
	if !r.nextContent(true) || r.marker() != "" {
		panic(r.fail(
			"not-yaml",
			"not YAML: the "+string(r.text[start])+" never closed by "+string(closing),
			atOffset(start),
		))
	}
}

// flowColon is whether a ':' follows node, making it a key: with a space after it, or
// right after a quoted string or collection, as JSON writes one.
func (r *reader) flowColon(node flowNode, start int, closing rune) bool {
	r.flowSpace(start, closing)
	if r.peek(0) != ':' {
		return false
	}
	after := r.peek(1)
	return node.jsonLike || afterIndicator(after) || flowIndicator(after)
}

func (r *reader) flowKey(node flowNode, at int) string {
	if !node.isKey {
		panic(r.fail("complex-key", node.why, atOffset(at), because(keyWhy)))
	}
	if node.plain {
		r.seen(node.key, node.at, true) // in place of the value it was read as
	}
	return node.key
}

func (r *reader) flowValue(start int, closing rune) any {
	r.flowSpace(start, closing)
	if char := r.peek(0); char == ',' || char == closing {
		r.start = nowhere
		return nil
	}
	at := r.pos
	found := r.flowNode(start, closing).value
	r.start = at
	return found
}

// flowNode is the node here, inside the [ or { at start. A ? before it marks it an
// explicit key: where the Python calls itself for the node after the ?, this goes round
// again, so that a run of them, however long, cannot use up the stack.
func (r *reader) flowNode(start int, closing rune) flowNode {
	explicit := false
	for {
		at := r.pos
		given := r.properties(nil)
		if given != nil {
			r.flowSpace(start, closing)
			if char := r.peek(0); char == ',' || char == closing || r.colonAt(r.pos) {
				empty := r.finish(given, scalar{text: "", plain: true, at: at})
				return flowNode{value: empty, why: "an anchor or tag on a key", explicit: explicit}
			}
		}
		char := r.peek(0)
		if char == '?' && given == nil && r.endsQuestion(r.peek(1), closing) {
			question := r.pos
			r.pos++
			r.flowSpace(start, closing)
			if char := r.peek(0); char == ',' || char == closing {
				panic(r.fail(noKeyRule, noKey, atOffset(question), because(keyWhy)))
			}
			explicit = true
			continue
		}
		if char == '*' {
			return flowNode{value: r.aliasWith(given), why: "an alias as a key", explicit: explicit}
		}
		if char == '[' || char == '{' {
			collection := r.finish(given, r.flowCollection())
			return flowNode{value: collection, jsonLike: true, why: "a list or map as a key", explicit: explicit}
		}
		node := r.flowScalar(given, at)
		node.explicit = explicit
		return node
	}
}

// endsQuestion is whether after, the character after a ?, makes it an explicit key's
// mark inside [ ] or { }, and not the start of plain text.
func (r *reader) endsQuestion(after, closing rune) bool {
	return afterIndicator(after) || after == ',' || after == closing
}

func (r *reader) flowScalar(given *props, at int) flowNode {
	quoted := r.peek(0) == '"' || r.peek(0) == '\''
	var found scalar
	if quoted {
		found = r.quotedScalar(at)
	} else {
		r.refuseExplicitKey()
		found = scalar{text: r.plain(-1, true), plain: true, at: at}
	}
	typed := r.finish(given, found)
	return flowNode{
		value:    typed,
		key:      found.text,
		isKey:    given == nil,
		plain:    found.plain,
		jsonLike: quoted,
		why:      "an anchor or tag on a key",
		at:       found.at,
	}
}
