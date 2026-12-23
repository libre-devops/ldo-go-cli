package jsonschema

import (
	"regexp"
	"regexp/syntax"
)

// Looking ahead and behind ----------------------------------------------------------------
//
// Go's regexp cannot look ahead or behind ((?=...), (?!...), (?<=...), (?<!...)), and
// Microsoft's schemas for Copilot agents do both: ^(?!\[\[)(.*?)(?<!\]\])$ is text that is
// not a [[token]]. A pattern that looks is still read by parse.go and compiled by
// regexp/syntax, Go's own, with a mark where each look was; the program that gives is run
// here, one character at a time and every way at once, as Go's regexp runs it, and at a
// mark the look's own program is run from there. A look is asked once at each place in a
// text, so matching stays in proportion to the text (squared, at the very worst).

// matcher is a pattern compiled: whether it matches somewhere in a text.
type matcher interface {
	MatchString(text string) bool
}

// look is one look ahead or behind: what must match there, or with negated must not.
type look struct {
	body    *program
	behind  bool
	negated bool
	// width is how many characters a look behind goes back: Python has it always the same.
	width int
}

// mark is what stands for look number in the text handed to regexp/syntax: a group, which
// nothing else read here is written as, holding the character of that number.
func mark(number int) string {
	return "(" + runeText(rune(number)) + ")"
}

// program is a pattern that looks, compiled: marks and all.
type program struct {
	code  *syntax.Prog
	looks []*look
}

// compiled is an expression written for Go's regexp, with the looks its marks are for.
func compiled(expression string, looks []*look) (matcher, bool) {
	if len(looks) == 0 {
		read, err := regexp.Compile(expression)
		return read, err == nil // more than Go's regexp holds: mostCost and maxNesting should keep any from here
	}
	return newProgram(expression, looks)
}

func newProgram(expression string, looks []*look) (*program, bool) {
	parsed, err := syntax.Parse(expression, syntax.Perl)
	if err != nil {
		return nil, false
	}
	code, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return nil, false
	}
	return &program{code: code, looks: looks}, true
}

// MatchString reports whether the program matches somewhere in text.
func (p *program) MatchString(text string) bool {
	searching := &search{text: []rune(text), held: map[*look][]answer{}, rooms: map[*program]*room{}}
	return searching.run(p, 0, false)
}

// answer is what a look found at one place in the text.
type answer int8

const (
	unasked answer = iota
	holds
	fails
)

// search is one text being searched: what each look found at each place, and the room each
// program runs in.
type search struct {
	text  []rune
	held  map[*look][]answer
	rooms map[*program]*room
}

// room is what running a program needs: the instructions it is at, those it goes to next,
// and which it has been to at this character.
type room struct {
	now, next []uint32
	stack     []uint32
	seen      []int
	turn      int
}

func (s *search) room(p *program) *room {
	found := s.rooms[p]
	if found == nil {
		found = &room{seen: make([]int, len(p.code.Inst))}
		s.rooms[p] = found
	}
	return found
}

// run reports whether p matches from at: starting there alone when anchored, else there or
// anywhere after.
func (s *search) run(p *program, at int, anchored bool) bool {
	room := s.room(p)
	room.now, room.next = room.now[:0], room.next[:0]
	room.turn++
	for place := at; ; place++ {
		if (place == at || !anchored) && s.follow(p, room, &room.now, uint32(p.code.Start), place) {
			return true
		}
		if place >= len(s.text) || (anchored && len(room.now) == 0) {
			return false
		}
		room.turn++
		char := s.text[place]
		for _, number := range room.now {
			instruction := &p.code.Inst[number]
			if instruction.MatchRune(char) && s.follow(p, room, &room.next, instruction.Out, place+1) {
				return true
			}
		}
		room.now, room.next = room.next, room.now[:0]
	}
}

// follow goes on from an instruction through everything that takes no character, keeping in
// list the instructions that take one: whether it reached a match.
func (s *search) follow(p *program, room *room, list *[]uint32, from uint32, place int) bool {
	room.stack = append(room.stack[:0], from)
	for len(room.stack) > 0 {
		number := room.stack[len(room.stack)-1]
		room.stack = room.stack[:len(room.stack)-1]
		if room.seen[number] == room.turn {
			continue
		}
		room.seen[number] = room.turn
		instruction := &p.code.Inst[number]
		switch instruction.Op {
		case syntax.InstMatch:
			return true
		case syntax.InstAlt, syntax.InstAltMatch:
			room.stack = append(room.stack, instruction.Arg, instruction.Out)
		case syntax.InstNop:
			room.stack = append(room.stack, instruction.Out)
		case syntax.InstEmptyWidth:
			if syntax.EmptyOp(instruction.Arg)&^s.around(place) == 0 {
				room.stack = append(room.stack, instruction.Out)
			}
		case syntax.InstCapture:
			// A mark's opening: the character inside it is the look's number, and the
			// pattern goes on after its closing, which is passed.
			if instruction.Arg%2 == 1 {
				room.stack = append(room.stack, instruction.Out)
				continue
			}
			inside := &p.code.Inst[instruction.Out]
			if s.looked(p.looks[inside.Rune[0]], place) {
				room.stack = append(room.stack, inside.Out)
			}
		case syntax.InstFail:
		default:
			*list = append(*list, number)
		}
	}
	return false
}

// around is what is true between the characters each side of a place: the start or end of
// the text or of a line, and whether a word starts or ends there.
func (s *search) around(place int) syntax.EmptyOp {
	before, after := rune(-1), rune(-1)
	if place > 0 {
		before = s.text[place-1]
	}
	if place < len(s.text) {
		after = s.text[place]
	}
	return syntax.EmptyOpContext(before, after)
}

// looked reports whether a look holds at a place, asking it there the first time only.
func (s *search) looked(asked *look, place int) bool {
	answers := s.held[asked]
	if answers == nil {
		answers = make([]answer, len(s.text)+1)
		s.held[asked] = answers
	}
	if answers[place] == unasked {
		start, matches := place, false
		if asked.behind {
			start -= asked.width
		}
		if start >= 0 {
			matches = s.run(asked.body, start, true)
		}
		answers[place] = fails
		if matches != asked.negated {
			answers[place] = holds
		}
	}
	return answers[place] == holds
}

// Widths ----------------------------------------------------------------------------------

// endless is the most characters a piece matches when there is no most.
const endless = 1 << 40

// width is the fewest and the most characters a piece matches, which Python has the same
// for what a look behind goes back over.
type width struct {
	least int
	most  int
}

// one is the width of a single character.
var one = width{1, 1}

// then is the width of a piece with another after it.
func (w width) then(next width) width {
	return width{min(w.least+next.least, endless), min(w.most+next.most, endless)}
}

// or is the width of a choice between two pieces.
func (w width) or(other width) width {
	return width{min(w.least, other.least), max(w.most, other.most)}
}

// times is the width of a piece taken least to most times (most below 0 is any number).
func (w width) times(least, most int) width {
	found := width{least: min(w.least*least, endless)}
	switch {
	case w.most == 0:
	case most < 0:
		found.most = endless
	default:
		found.most = min(w.most*most, endless)
	}
	return found
}

// lookPiece is look number as a piece of the pattern it is in: it takes no characters, and
// unlike ^ and \b it may be repeated.
func lookPiece(number, cost int) piece {
	return piece{text: mark(number), whole: true, copies: 1, cost: max(cost, 1)}
}
