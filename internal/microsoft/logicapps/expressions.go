package logicapps

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// Workflow Definition Language expressions: read them, and say what Azure would refuse.
//
// A string value in a definition is an expression when it starts with @ (@@ writes a
// literal @), and holds one anywhere as @{...} (@@{ writes a literal @{). Azure refuses to
// save a workflow holding an expression it cannot read, or one calling a function the
// language does not have; ExpressionProblems finds both offline, and a function Microsoft
// has deprecated.
//
// An expression is calls, text in single quotes (two of them together are one quote), numbers, true, false and
// null, then any indexing: body('Read')?['id'], item().name. The functions are those of
// Microsoft's reference (Functions), read in any case, as the engine reads them. A
// Terraform template's unrendered ${...}, blanked to TokenMark, is taken as a value: what
// it renders to cannot be known.

// Functions is every function in Microsoft's reference of the language's functions
// (learn.microsoft.com/azure/logic-apps/expression-functions-reference), then actionBody
// and actionOutputs: shorthand for body() and outputs(), in the reference until it was
// rewritten, and still in workflows the designer wrote then.
var Functions = []string{
	"action", "actions", "add", "addDays", "addHours", "addMinutes", "addProperty",
	"addSeconds", "addToTime", "and", "array", "base64", "base64ToBinary", "base64ToJson",
	"base64ToString", "binary", "body", "bool", "chunk", "coalesce", "concat", "contains",
	"convertFromUtc", "convertTimeZone", "convertToUtc", "createArray", "dataUri",
	"dataUriToBinary", "dataUriToString", "dateDifference", "dayOfMonth", "dayOfWeek",
	"dayOfYear", "decimal", "decodeBase64", "decodeDataUri", "decodeUriComponent",
	"decodeXmlName", "decodeXmlValue", "div", "empty", "encodeBase64", "encodeUriComponent",
	"encodeXmlName", "encodeXmlValue", "endsWith", "equals", "first", "float",
	"formatDateTime", "formatNumber", "formatTimeSpan", "formDataMultiValues",
	"formDataValue", "getFutureTime", "getPastTime", "greater", "greaterOrEquals", "guid",
	"if", "indexOf", "int", "intersection", "isFloat", "isInt", "item", "items",
	"iterationIndexes", "join", "json", "last", "lastIndexOf", "length", "less",
	"lessOrEquals", "listCallbackUrl", "max", "mergeObjects", "min", "mod", "mul",
	"multipartBody", "not", "nthIndexOf", "or", "outputs", "parameters", "parse",
	"parseDateTime", "pow", "rand", "range", "removeProperty", "replace", "result",
	"reverse", "setProperty", "skip", "slice", "sort", "split", "startOfDay", "startOfHour",
	"startOfMonth", "startsWith", "string", "strongEquals", "sub", "substring",
	"subtractFromTime", "take", "ticks", "toLower", "toUpper", "trigger", "triggerBody",
	"triggerFormDataMultiValues", "triggerFormDataValue", "triggerMultipartBody",
	"triggerOutputs", "trim", "trimByteOrderMark", "union", "uriComponent",
	"uriComponentToBinary", "uriComponentToString", "uriHost", "uriPath", "uriPathAndQuery",
	"uriPort", "uriQuery", "uriScheme", "utcNow", "variables", "workflow", "xml", "xpath",
	"actionBody", "actionOutputs",
}

// Deprecated is each deprecated function, with the one the reference says to use instead.
var Deprecated = map[string]string{"decodeBase64": "base64ToString", "parse": "json"}

var (
	knownFunctions = loweredNames(Functions)
	// insteadOf is Deprecated by lower case name.
	insteadOf = func() map[string]string {
		found := map[string]string{}
		for name, instead := range Deprecated {
			found[util.ASCIILower(name)] = instead
		}
		return found
	}()
)

func loweredNames(names []string) map[string]bool {
	found := make(map[string]bool, len(names))
	for _, name := range names {
		found[util.ASCIILower(name)] = true
	}
	return found
}

// ExpressionError is an expression that cannot be read: an Input error. Reason says why,
// and Position counts from 1 in the expression's text, in characters, and is 0 when the
// fault is the whole of it.
type ExpressionError struct {
	Reason   string
	Position int
	err      *errs.Error
}

func (e *ExpressionError) Error() string { return e.Reason }

// Unwrap is the Input error this is, so errs.As and errs.Is answer for it.
func (e *ExpressionError) Unwrap() error { return e.err }

func expressionError(reason string, position int) *ExpressionError {
	return &ExpressionError{Reason: reason, Position: position, err: errs.Inputf("%s", reason)}
}

// Node is one part of an expression read: a Literal, a Call or an Index.
type Node interface{ isNode() }

// Literal is text, a number, true, false or null, as written in the expression: its
// Value is a string, a whole number or float (as core/value holds them), a bool or nil.
type Literal struct{ Value any }

// Call is a function call, such as body('Read').
type Call struct {
	Name      string
	Arguments []Node
}

// Index is base['key'] or base.key; with ? (Safe), null and not an error when there is no
// such key.
type Index struct {
	Base Node
	Key  Node
	Safe bool
}

func (Literal) isNode() {}
func (Call) isNode()    {}
func (Index) isNode()   {}

// ExpressionProblem is what Azure would make of an expression: an error it refuses, or a
// warning.
type ExpressionProblem struct {
	Severity string
	Rule     string
	Message  string
}

type token struct {
	kind     string // string, number, name or op
	text     string
	position int // from 1, in the expression
}

// ParseExpression is the expression text (without its @ or @{}) as a tree; an
// *ExpressionError saying where, when it cannot be read.
func ParseExpression(text string) (Node, error) {
	characters := []rune(text)
	found, err := tokens(characters)
	if err != nil {
		return nil, err
	}
	reader := &parser{tokens: found, end: len(characters) + 1}
	node, err := reader.expression()
	if err != nil {
		return nil, err
	}
	if !reader.done() {
		extra := reader.tokens[reader.position]
		return nil, expressionError(fmt.Sprintf(`"%s" follows the end of it`, extra.text), extra.position)
	}
	return node, nil
}

func tokens(text []rune) ([]token, error) {
	var found []token
	position := 0
	for {
		for position < len(text) && util.PythonSpace(text[position]) {
			position++
		}
		if position == len(text) {
			break
		}
		kind, end := tokenAt(text, position)
		if kind == "" {
			return nil, expressionError(fmt.Sprintf(`"%c" is not part of the language`, text[position]), position+1)
		}
		found = append(found, token{kind, string(text[position:end]), position + 1})
		position = end
	}
	if len(found) == 0 {
		return nil, expressionError("it is empty", 0)
	}
	return found, nil
}

// tokenAt is the kind of the token starting at position and where it ends, trying text in
// quotes, a number, a name and then an operator, as the Python's one pattern does; "" when
// none starts there.
func tokenAt(text []rune, position int) (string, int) {
	if end := quotedEnd(text, position); end > 0 {
		return "string", end
	}
	if end := numberEnd(text, position); end > 0 {
		return "number", end
	}
	if end := nameEnd(text, position); end > 0 {
		return "name", end
	}
	if end := operatorEnd(text, position); end > 0 {
		return "op", end
	}
	return "", 0
}

// quotedEnd is where the text in single quotes starting at position ends, or 0. Two
// quotes inside are a quote. Text never closed still ends at the last two quotes it holds,
// the first of them closing it: what the Python's pattern for quoted text matches once it has tried
// everything longer.
func quotedEnd(text []rune, position int) int {
	if text[position] != '\'' {
		return 0
	}
	lastPair := -1
	for index := position + 1; index < len(text); index++ {
		if text[index] != '\'' {
			continue
		}
		if index+1 < len(text) && text[index+1] == '\'' {
			lastPair = index
			index++
			continue
		}
		return index + 1
	}
	if lastPair >= 0 {
		return lastPair + 1
	}
	return 0
}

// numberEnd is where the number starting at position ends, or 0: -?(\d+(\.\d+)?|\.\d+),
// its digits any decimal digit Unicode has, as Python's \d reads them.
func numberEnd(text []rune, position int) int {
	index := position
	if text[index] == '-' {
		index++
	}
	whole := digitsEnd(text, index)
	if whole > index {
		if fraction := fractionEnd(text, whole); fraction > 0 {
			return fraction
		}
		return whole
	}
	return fractionEnd(text, index)
}

// digitsEnd is where the run of digits starting at index ends: index when there is none.
func digitsEnd(text []rune, index int) int {
	for index < len(text) && unicode.IsDigit(text[index]) {
		index++
	}
	return index
}

// fractionEnd is where a point and the digits after it, starting at index, end; 0 when
// that is not what is there.
func fractionEnd(text []rune, index int) int {
	if index < len(text) && text[index] == '.' {
		if end := digitsEnd(text, index+1); end > index+1 {
			return end
		}
	}
	return 0
}

func nameEnd(text []rune, position int) int {
	if !isNameStart(text[position]) {
		return 0
	}
	index := position + 1
	for index < len(text) && (isNameStart(text[index]) || (text[index] >= '0' && text[index] <= '9')) {
		index++
	}
	return index
}

func isNameStart(char rune) bool {
	return (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || char == '_'
}

func operatorEnd(text []rune, position int) int {
	if text[position] == '?' && position+1 < len(text) && (text[position+1] == '[' || text[position+1] == '.') {
		return position + 2
	}
	if strings.ContainsRune("(),[].", text[position]) {
		return position + 1
	}
	return 0
}

// parser is a recursive descent over the tokens: a call or a literal, then any indexing.
type parser struct {
	tokens   []token
	position int
	end      int
}

func (p *parser) done() bool { return p.position >= len(p.tokens) }

// peek is the next token's text, and "" with false when there is none.
func (p *parser) peek() (string, bool) {
	if p.done() {
		return "", false
	}
	return p.tokens[p.position].text, true
}

func (p *parser) next(text string) bool {
	found, ok := p.peek()
	return ok && found == text
}

// take is the next token, which must be one of wanted (said as the message says it).
func (p *parser) take(wanted string) (token, error) {
	if p.done() {
		return token{}, expressionError(fmt.Sprintf("it ends where %s is needed", wanted), p.end)
	}
	found := p.tokens[p.position]
	p.position++
	return found, nil
}

func (p *parser) expect(text, wanted string) error {
	found, err := p.take(wanted)
	if err != nil {
		return err
	}
	if found.text != text {
		return expressionError(fmt.Sprintf(`%s is needed, not "%s"`, wanted, found.text), found.position)
	}
	return nil
}

func (p *parser) expression() (Node, error) {
	node, err := p.primary()
	if err != nil {
		return nil, err
	}
	for p.next("[") || p.next("?[") || p.next(".") || p.next("?.") {
		operator, _ := p.take("an index")
		var key Node
		if operator.text == "[" || operator.text == "?[" {
			if key, err = p.expression(); err != nil {
				return nil, err
			}
			if err := p.expect("]", `"]"`); err != nil {
				return nil, err
			}
		} else {
			name, err := p.take("a property name")
			if err != nil {
				return nil, err
			}
			if name.kind != "name" {
				return nil, expressionError(fmt.Sprintf(`a property name is needed after "%s", not "%s"`, operator.text, name.text), name.position)
			}
			key = Literal{name.text}
		}
		node = Index{Base: node, Key: key, Safe: strings.HasPrefix(operator.text, "?")}
	}
	return node, nil
}

func (p *parser) primary() (Node, error) {
	found, err := p.take("a value")
	if err != nil {
		return nil, err
	}
	switch found.kind {
	case "string":
		return Literal{strings.ReplaceAll(found.text[1:len(found.text)-1], "''", "'")}, nil
	case "number":
		return Literal{numberValue(found.text)}, nil
	}
	if found.kind != "name" {
		return nil, expressionError(fmt.Sprintf(`a value is needed, not "%s"`, found.text), found.position)
	}
	if !p.next("(") {
		return p.bareName(found)
	}
	p.position++
	arguments := []Node{}
	if !p.next(")") {
		argument, err := p.expression()
		if err != nil {
			return nil, err
		}
		arguments = append(arguments, argument)
		for p.next(",") {
			p.position++
			if argument, err = p.expression(); err != nil {
				return nil, err
			}
			arguments = append(arguments, argument)
		}
	}
	if err := p.expect(")", `")" or ","`); err != nil {
		return nil, err
	}
	return Call{Name: found.text, Arguments: arguments}, nil
}

// bareName is true, false, null or a template's token: the only names that are values
// without brackets.
func (p *parser) bareName(found token) (Node, error) {
	switch found.text {
	case "true":
		return Literal{true}, nil
	case "false":
		return Literal{false}, nil
	case "null":
		return Literal{nil}, nil
	}
	if strings.Contains(found.text, TokenMark) {
		return Literal{found.text}, nil
	}
	return nil, expressionError(fmt.Sprintf("%s is not a value: a function is called with brackets, %s(...)", found.text, found.text), found.position)
}

// numberValue is a number token as Python reads it: a float when it holds a point, else a
// whole number, however long.
func numberValue(text string) any {
	digits := asciiDigits(text)
	if strings.Contains(digits, ".") {
		parsed, _ := strconv.ParseFloat(digits, 64) // one too big is an infinity, as in Python
		return parsed
	}
	whole, _ := new(big.Int).SetString(digits, 10)
	return value.FromBig(whole)
}

// asciiDigits is text with each decimal digit of another script as 0 to 9.
func asciiDigits(text string) string {
	var out strings.Builder
	for _, char := range text {
		if digit, ok := decimalDigit(char); ok {
			out.WriteByte(byte('0' + digit))
			continue
		}
		out.WriteRune(char)
	}
	return out.String()
}

// Segment is one part of a string value: an expression, or literal text.
type Segment struct {
	Expression bool
	Text       string
}

// ExpressionSegments is text in parts, each an expression or literal text.
//
// @expression is one expression, @@ at the start writes a literal @, and @{...} holds one
// anywhere (@@{ writes a literal @{). Text in quotes inside may hold braces. An @{ never
// closed is an *ExpressionError.
func ExpressionSegments(text string) ([]Segment, error) {
	if strings.HasPrefix(text, "@@") {
		return []Segment{{false, text[1:]}}, nil
	}
	if strings.HasPrefix(text, "@") && !strings.HasPrefix(text, "@{") {
		return []Segment{{true, text[1:]}}, nil
	}
	characters := []rune(text)
	parts := []Segment{}
	literal := ""
	position := 0
	for {
		start := interpolationAt(characters, position)
		if start < 0 {
			break
		}
		if start > 0 && characters[start-1] == '@' { // @@{ is a literal @{
			literal += string(characters[position:start-1]) + "@{"
			position = start + 2
			continue
		}
		literal += string(characters[position:start])
		if literal != "" {
			parts = append(parts, Segment{false, literal})
			literal = ""
		}
		end, err := closingBrace(characters, start+2)
		if err != nil {
			return nil, err
		}
		parts = append(parts, Segment{true, string(characters[start+2 : end])})
		position = end + 1
	}
	literal += string(characters[position:])
	if literal != "" {
		parts = append(parts, Segment{false, literal})
	}
	return parts, nil
}

// interpolationAt is where the first @{ at or after position starts, or -1.
func interpolationAt(text []rune, position int) int {
	for index := position; index+1 < len(text); index++ {
		if text[index] == '@' && text[index+1] == '{' {
			return index
		}
	}
	return -1
}

// closingBrace is where the } closing an @{ is: the first outside text in quotes. The
// language has no braces of its own, so one before it is a fault ParseExpression names.
func closingBrace(text []rune, position int) (int, error) {
	quoted := false
	for index := position; index < len(text); index++ {
		switch {
		case text[index] == '\'':
			quoted = !quoted // '' inside text closes and reopens it: still quoted
		case !quoted && text[index] == '}':
			return index, nil
		}
	}
	return 0, expressionError("its @{ is never closed with }", position-1)
}

// CallsIn is every function call in the tree, outermost first.
func CallsIn(node Node) []Call {
	switch found := node.(type) {
	case Call:
		calls := []Call{found}
		for _, argument := range found.Arguments {
			calls = append(calls, CallsIn(argument)...)
		}
		return calls
	case Index:
		return append(CallsIn(found.Base), CallsIn(found.Key)...)
	}
	return nil
}

// IsExpression reports whether text, a string value in a definition, holds an expression.
func IsExpression(text string) bool {
	return (strings.HasPrefix(text, "@") && !strings.HasPrefix(text, "@@")) || strings.Contains(text, "@{")
}

// ExpressionProblems is what Azure would refuse in the expressions a string value holds:
// one it cannot read, a function the language does not have (naming the one meant); and a
// warning of a deprecated function. A value holding a template's token that cannot be read
// is passed over: what the token renders to may make it whole.
func ExpressionProblems(text string) []ExpressionProblem {
	parts, err := ExpressionSegments(text)
	if err != nil {
		if strings.Contains(text, TokenMark) {
			return []ExpressionProblem{}
		}
		return []ExpressionProblem{unreadable(text, 0, err)}
	}
	whole := strings.HasPrefix(text, "@") && !strings.HasPrefix(text, "@{") && !strings.HasPrefix(text, "@@")
	found := []ExpressionProblem{}
	for _, part := range parts {
		if !part.Expression {
			continue
		}
		shown, offset := "@{"+part.Text+"}", 2
		if whole {
			shown, offset = "@"+part.Text, 1
		}
		found = append(found, expressionProblems(part.Text, shown, offset)...)
	}
	return found
}

func expressionProblems(expression, shown string, offset int) []ExpressionProblem {
	node, err := ParseExpression(expression)
	if err != nil {
		if strings.Contains(expression, TokenMark) {
			return nil
		}
		return []ExpressionProblem{unreadable(shown, offset, err)}
	}
	var found []ExpressionProblem
	for _, call := range CallsIn(node) {
		if problem := FunctionProblem(call.Name); problem != nil {
			found = append(found, *problem)
		}
	}
	return found
}

// FunctionProblem is what Azure would make of a call to function name: an error when the
// language has no such function (naming the one meant), a warning when it is deprecated,
// and nil otherwise, or when a template's token names it.
func FunctionProblem(name string) *ExpressionProblem {
	lowered := util.ASCIILower(name)
	if !knownFunctions[lowered] {
		if strings.Contains(name, TokenMark) {
			return nil
		}
		message := name + "() is not a function the workflow definition language has"
		if meant, ok := util.Closest(name, Functions); ok && meant != "" {
			message += ": did you mean " + meant + "()?"
		}
		return &ExpressionProblem{"error", "expression-unknown-function", message}
	}
	if instead, deprecated := insteadOf[lowered]; deprecated {
		return &ExpressionProblem{"warning", "expression-deprecated", name + "() is deprecated: use " + instead + "() instead"}
	}
	return nil
}

// unreadable is an expression that cannot be read, as written (shown, the expression
// starting offset characters into it), and where: a long one is shown around the fault.
func unreadable(shown string, offset int, err error) ExpressionProblem {
	fault, _ := err.(*ExpressionError)
	if fault.Position == 0 {
		return ExpressionProblem{"error", "expression-syntax", "cannot read " + shown + ": " + fault.Reason}
	}
	position := fault.Position + offset
	message := fmt.Sprintf("cannot read %s: %s (character %d)", around(shown, position), fault.Reason, position)
	return ExpressionProblem{"error", "expression-syntax", message}
}

// around is shown if it is short; else the 60 characters around position, marked as part
// of more with "...".
func around(shown string, position int) string {
	characters := []rune(shown)
	if len(characters) <= 60 {
		return shown
	}
	start := max(0, position-40)
	end := min(len(characters), start+60)
	before, after := "", ""
	if start > 0 {
		before = "..."
	}
	if end < len(characters) {
		after = "..."
	}
	if start > end {
		start = end
	}
	return before + string(characters[start:end]) + after
}
