package policy

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// Azure Resource Manager template expressions, as an Azure Policy rule uses them.
//
// A string is an expression when it starts with [ and ends with ]; one that starts [[ is
// text, less its first [. An expression is a function call, text in single quotes ('' is a
// quote), a whole or decimal number, or true, false and null, then any property (.name)
// or index ([0], ['name']) of what it gives. Function names are read in any case, as
// Azure reads them.
//
// What the rule reads from outside itself (its parameters, the resource's fields, the
// members a count is on, the time) comes from a Scope. A function Azure cannot evaluate (a
// property an object lacks, int('ten')) is a *Failure: Azure fails the evaluation, which
// denies a request. A function that cannot be evaluated offline, because Azure's workings
// are not published (uniqueString, guid), is an Input error saying so.

// Failure is a function Azure cannot evaluate with what it was given. Azure fails the
// evaluation, and a failed evaluation denies a request. It is an Input error too.
type Failure struct{ input *errs.Error }

func (f *Failure) Error() string { return f.input.Message }

// Unwrap is the Input error, so errs.As and errs.Is find it.
func (f *Failure) Unwrap() error { return f.input }

// failure is a *Failure with a message.
func failure(format string, args ...any) error {
	return &Failure{input: errs.Inputf(format, args...)}
}

// IsFailure reports whether err is a *Failure: an evaluation Azure fails.
func IsFailure(err error) bool {
	var found *Failure
	return errors.As(err, &found)
}

// Node is a part of an expression: a *Literal, a *Call or a *Member.
type Node interface{ isNode() }

// Literal is text, a number, true, false or null.
type Literal struct{ Value any }

// Call is a function, by the name it was written with, and its arguments.
type Call struct {
	Name      string
	Arguments []Node
}

// Member is .name or [index] on what Base gives.
type Member struct{ Base, Key Node }

func (*Literal) isNode() {}
func (*Call) isNode()    {}
func (*Member) isNode()  {}

// Scope is what an expression reads from outside itself.
type Scope interface {
	// Parameter is the value of the parameter name.
	Parameter(name string) (any, error)
	// Field is field(name): the field's value, as Azure's field() gives it.
	Field(name string) (any, error)
	// Current is current(name), or current() when named is false: the member of a count.
	Current(name string, named bool) (any, error)
	// Now is the time utcNow() gives.
	Now() time.Time
	// RequestContext is requestContext(): what is known of the request.
	RequestContext() object
	// Policy is policy(): the assignment and definition being evaluated.
	Policy() object
	// ResourceGroup is resourceGroup(): the resource's resource group.
	ResourceGroup() (object, error)
	// Subscription is subscription(): the resource's subscription.
	Subscription() (object, error)
}

// IsExpression reports whether found is a string holding an expression, not text.
func IsExpression(found any) bool {
	text, ok := found.(string)
	return ok && strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") && !strings.HasPrefix(text, "[[")
}

// LiteralText is text as Azure reads it: [[ at the start stands for [.
func LiteralText(text string) string {
	if strings.HasPrefix(text, "[[") {
		return text[1:]
	}
	return text
}

// EvaluateText is found as Azure reads it: an expression's result, text with [[ read, or
// found itself when it is not text.
func EvaluateText(found any, scope Scope) (any, error) {
	if IsExpression(found) {
		text := found.(string)
		node, err := Parse(text[1 : len(text)-1])
		if err != nil {
			return nil, err
		}
		return EvaluateNode(node, scope)
	}
	if text, ok := found.(string); ok {
		return LiteralText(text), nil
	}
	return found, nil
}

// EvaluateNode is what node gives, with scope for what it reads from outside itself.
func EvaluateNode(node Node, scope Scope) (any, error) {
	switch v := node.(type) {
	case *Literal:
		return v.Value, nil
	case *Member:
		base, err := EvaluateNode(v.Base, scope)
		if err != nil {
			return nil, err
		}
		key, err := EvaluateNode(v.Key, scope)
		if err != nil {
			return nil, err
		}
		return member(base, key)
	}
	return call(node.(*Call), scope)
}

// CallsIn is every call in node, outermost first.
func CallsIn(node Node) []*Call {
	var found []*Call
	switch v := node.(type) {
	case *Call:
		found = append(found, v)
		for _, argument := range v.Arguments {
			found = append(found, CallsIn(argument)...)
		}
	case *Member:
		found = append(found, CallsIn(v.Base)...)
		found = append(found, CallsIn(v.Key)...)
	}
	return found
}

// member is base.key or base[key], with property names in any case, as Azure reads them.
func member(base, key any) (any, error) {
	if mapping, ok := base.(object); ok {
		if name, ok := key.(string); ok {
			found, there := lookup(mapping, name)
			if !there {
				return nil, failure("the object has no property %s", util.PythonRepr(name))
			}
			return found, nil
		}
	}
	if items, ok := base.([]any); ok && isWhole(key) {
		index, _ := value.Big(key)
		if index.Sign() < 0 || index.Cmp(big.NewInt(int64(len(items)))) >= 0 {
			return nil, failure("index %s is outside an array of %d", index, len(items))
		}
		return items[index.Int64()], nil
	}
	return nil, failure("%s has no %s index %s", kind(base), kind(key), pyRepr(key))
}

// PolicyTime is moment as utcNow() writes it: yyyy-MM-ddTHH:mm:ss.fffffffZ, in UTC, to
// the microsecond.
func PolicyTime(moment time.Time) string {
	return moment.UTC().Format("2006-01-02T15:04:05.000000") + "0Z"
}

// Parsing -------------------------------------------------------------------------------

// token is one part of an expression's text: its kind (string, number, name or op), its
// text, and where it starts, counted in characters from 1.
type token struct {
	kind     string
	text     string
	position int
}

// expressionError is an expression that cannot be read, saying where.
func expressionError(message string, text []rune, position int) error {
	return errs.Inputf("%s, at character %d of [%s]", message, position, string(text)).
		WithHint("an expression is calls, 'text', numbers and true, false or null, with .property or [index] after any of them")
}

// Parse is the expression text (without its brackets) as a tree, or an Input error
// saying where it cannot be read.
func Parse(text string) (Node, error) {
	characters := []rune(text)
	tokens, err := tokenize(characters)
	if err != nil {
		return nil, err
	}
	reading := &parser{text: characters, tokens: tokens}
	return reading.whole()
}

type parser struct {
	text   []rune
	tokens []token
	at     int
}

func (p *parser) fail(message string, position int) error {
	return expressionError(message, p.text, position)
}

func (p *parser) whole() (Node, error) {
	if len(p.tokens) == 0 {
		return nil, p.fail("the expression is empty", 1)
	}
	node, err := p.expression()
	if err != nil {
		return nil, err
	}
	if p.at < len(p.tokens) {
		next := p.tokens[p.at]
		return nil, p.fail(util.PythonRepr(next.text)+" follows a complete expression", next.position)
	}
	return node, nil
}

func (p *parser) expression() (Node, error) {
	node, err := p.primary()
	if err != nil {
		return nil, err
	}
	for p.peek(".", "[") {
		opened, _ := p.take()
		if opened.text == "." {
			name, err := p.expect("name", "a property name after '.'")
			if err != nil {
				return nil, err
			}
			node = &Member{Base: node, Key: &Literal{Value: name.text}}
			continue
		}
		key, err := p.expression()
		if err != nil {
			return nil, err
		}
		if err := p.expectOp("]"); err != nil {
			return nil, err
		}
		node = &Member{Base: node, Key: key}
	}
	return node, nil
}

func (p *parser) primary() (Node, error) {
	next, err := p.take()
	if err != nil {
		return nil, err
	}
	switch {
	case next.kind == "string":
		inner := next.text[1 : len(next.text)-1]
		return &Literal{Value: strings.ReplaceAll(inner, "''", "'")}, nil
	case next.kind == "number":
		return &Literal{Value: numberLiteral(next.text)}, nil
	case next.kind == "name" && p.peek("("):
		return p.call(next)
	case next.kind == "name":
		switch strings.ToLower(next.text) {
		case "true":
			return &Literal{Value: true}, nil
		case "false":
			return &Literal{Value: false}, nil
		case "null":
			return &Literal{Value: nil}, nil
		}
	}
	return nil, p.fail(util.PythonRepr(next.text)+" cannot start a value", next.position)
}

// numberLiteral is a number as written: a float when it has a point, else a whole number.
func numberLiteral(text string) any {
	if strings.Contains(text, ".") {
		parsed, _ := strconv.ParseFloat(text, 64)
		return parsed
	}
	number, _ := new(big.Int).SetString(text, 10)
	return value.FromBig(number)
}

func (p *parser) call(name token) (Node, error) {
	_, _ = p.take()
	arguments := []Node{}
	if !p.peek(")") {
		argument, err := p.expression()
		if err != nil {
			return nil, err
		}
		arguments = append(arguments, argument)
		for p.peek(",") {
			_, _ = p.take()
			argument, err := p.expression()
			if err != nil {
				return nil, err
			}
			arguments = append(arguments, argument)
		}
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	return &Call{Name: name.text, Arguments: arguments}, nil
}

func (p *parser) peek(ops ...string) bool {
	if p.at >= len(p.tokens) {
		return false
	}
	next := p.tokens[p.at]
	for _, op := range ops {
		if next.kind == "op" && next.text == op {
			return true
		}
	}
	return false
}

func (p *parser) take() (token, error) {
	if p.at >= len(p.tokens) {
		return token{}, p.fail("the expression ends early", len(p.text)+1)
	}
	next := p.tokens[p.at]
	p.at++
	return next, nil
}

func (p *parser) expect(kind, what string) (token, error) {
	next, err := p.take()
	if err != nil {
		return token{}, err
	}
	if next.kind != kind {
		return token{}, p.fail(fmt.Sprintf("%s was expected, not %s", what, util.PythonRepr(next.text)), next.position)
	}
	return next, nil
}

func (p *parser) expectOp(op string) error {
	next, err := p.take()
	if err != nil {
		return err
	}
	if next.kind != "op" || next.text != op {
		return p.fail(fmt.Sprintf("%s was expected, not %s", util.PythonRepr(op), util.PythonRepr(next.text)), next.position)
	}
	return nil
}

// tokenize is the tokens of text, or an Input error at the first that cannot be read.
func tokenize(text []rune) ([]token, error) {
	tokens := []token{}
	position := 0
	for position < len(text) {
		start := position
		for start < len(text) && util.PythonSpace(text[start]) {
			start++
		}
		if start == len(text) {
			break
		}
		kind, end := readToken(text, start)
		if kind == "" {
			shown := string(text[start:min(start+10, len(text))])
			return nil, expressionError(util.PythonRepr(shown)+" cannot be read", text, start+1)
		}
		tokens = append(tokens, token{kind: kind, text: string(text[start:end]), position: start + 1})
		position = end
	}
	return tokens, nil
}

// readToken is the kind of the token at start and where it ends, or no kind when there
// is none there.
func readToken(text []rune, start int) (string, int) {
	char := text[start]
	switch {
	case char == '\'':
		end := quotedEnd(text, start)
		if end < 0 {
			return "", 0
		}
		return "string", end
	case char == '-' || isDigit(char):
		return numberEnd(text, start)
	case char == '_' || isASCIILetter(char):
		end := start + 1
		for end < len(text) && (text[end] == '_' || isASCIILetter(text[end]) || isDigit(text[end])) {
			end++
		}
		return "name", end
	case strings.ContainsRune("(),[].", char):
		return "op", start + 1
	}
	return "", 0
}

// quotedEnd is where text quoted at start ends, or -1 when no quote closes it. A doubled
// quote is a quote, unless nothing closes the text after it, when its first half closes
// it (as a regular expression backtracking to it would read it).
func quotedEnd(text []rune, start int) int {
	lastPair := -1
	for index := start + 1; index < len(text); {
		if text[index] != '\'' {
			index++
			continue
		}
		if index+1 < len(text) && text[index+1] == '\'' {
			lastPair = index
			index += 2
			continue
		}
		return index + 1
	}
	if lastPair >= 0 {
		return lastPair + 1
	}
	return -1
}

// numberEnd is a number's kind and end: digits after an optional minus sign, then a point
// and digits, or no kind when no digit follows the minus sign.
func numberEnd(text []rune, start int) (string, int) {
	index := start
	if text[index] == '-' {
		index++
	}
	digits := index
	for index < len(text) && isDigit(text[index]) {
		index++
	}
	if index == digits {
		return "", 0
	}
	if index+1 < len(text) && text[index] == '.' && isDigit(text[index+1]) {
		index++
		for index < len(text) && isDigit(text[index]) {
			index++
		}
	}
	return "number", index
}

func isDigit(char rune) bool { return char >= '0' && char <= '9' }

func isASCIILetter(char rune) bool {
	return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}
