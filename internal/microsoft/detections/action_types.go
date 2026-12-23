package detections

// Whether the ActionType values a query compares are ones Defender writes.
//
// A rule that compares ActionType with a value Defender never writes can never fire, and
// its tests pass all the same, since a test's rows are written by the hand that wrote the
// query: a rule once looked for "SID History changed", where Defender writes "SID-History
// changed". Microsoft lists each table's action types only in the Defender portal's schema
// reference. XDRInternals (https://xdrinternals.com, MIT licensed) publishes that list as
// JSON, and a repository can add to it with a file of the same shape:
//
//	[{"TableName": "IdentityDirectoryEvents", "ActionTypes": ["Account Delegation changed"]}]
//
// A query is checked only when every table it reads that has an ActionType column is on a
// list: CloudAppEvents, whose action types are Office 365's audit operations, is on none,
// and a value compared in a query that reads it could be its.
//
// So:
//
//	listed, err := ReadActionTypes([]string{"action-types.json"})
//	ActionTypeProblems(query, listed) // each unknown value, placed in the query

import (
	"sort"
	"strings"
	"sync"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const (
	// ActionTypeColumn is the column whose compared values are checked.
	ActionTypeColumn = "ActionType"
	// ActionTypeRule is the rule of every note this check gives.
	ActionTypeRule = "action-type"

	actionTypesShape = `[{"TableName": "DeviceEvents", "ActionTypes": ["AntivirusDetection", ...]}]`
)

// ActionTypes is each table's action types, by the table's name: each once, in order.
type ActionTypes map[string][]string

// How each comparison treats case: true where it is case sensitive.
var (
	equalsOperators = map[string]bool{"==": true, "!=": true, "=~": false, "!~": false}
	inOperators     = map[string]bool{"in": true, "!in": true, "in~": false, "!in~": false}
)

// The operators that match part of a value, each with the test a listed value must pass.
// has matches whole terms, and is taken as contains here: a looser test, so never a false
// alarm.
var partOperators = map[string]func(listed, value string) bool{
	"startswith": strings.HasPrefix,
	"endswith":   strings.HasSuffix,
	"contains":   strings.Contains,
	"has":        strings.Contains,
}

// ReadActionTypes is each table's action types, from every file in paths together: JSON or
// YAML lists of TableName and ActionTypes, as XDRInternals publishes them.
func ReadActionTypes(paths []string) (ActionTypes, error) {
	found := map[string]map[string]bool{}
	for _, path := range pathlib.Texts(paths) {
		file, err := textfiles.Read(path)
		if err != nil {
			return nil, err
		}
		document, err := actionTypesDocument(path, file.Text)
		if err != nil {
			return nil, err
		}
		if err := addActionTypes(found, document, path); err != nil {
			return nil, err
		}
	}
	return actionTypesOf(found), nil
}

// ParseActionTypes is each table's action types from document, a list of TableName and
// ActionTypes, checked; source names where it came from, for the errors.
func ParseActionTypes(document any, source string) (ActionTypes, error) {
	found := map[string]map[string]bool{}
	if err := addActionTypes(found, value.Normal(document), source); err != nil {
		return nil, err
	}
	return actionTypesOf(found), nil
}

// addActionTypes adds to found the action types document lists for each table.
func addActionTypes(found map[string]map[string]bool, document any, source string) error {
	if object, isObject := objectOf(document); isObject {
		document = anyCase(object, "tables")
	}
	entries, isList := document.([]any)
	if !isList {
		return errs.Inputf("%s is not a list of tables' action types", source).WithHint("write %s", actionTypesShape)
	}
	for _, entry := range entries {
		table, values, err := actionTypesEntry(source, entry)
		if err != nil {
			return err
		}
		if found[table] == nil {
			found[table] = map[string]bool{}
		}
		for _, held := range values {
			found[table][held] = true
		}
	}
	return nil
}

// actionTypesOf is found with each table's values in order.
func actionTypesOf(found map[string]map[string]bool) ActionTypes {
	listed := ActionTypes{}
	for table, values := range found {
		listed[table] = make([]string, 0, len(values))
		for held := range values {
			listed[table] = append(listed[table], held)
		}
		sort.Strings(listed[table])
	}
	return listed
}

// actionTypesDocument is what a file of action types holds, read as JSON when it is named
// .json and as YAML otherwise.
func actionTypesDocument(path, text string) (any, error) {
	if util.ASCIILower(pathlib.Suffix(path)) == ".json" {
		document, err := loadJSON(text)
		if err != nil {
			return nil, errs.Inputf("%s is not JSON: %v", path, err)
		}
		return document, nil
	}
	scanned := yamlreader.Scan(text)
	if scanned.Err != nil {
		return nil, errs.Inputf("%s is not YAML: %v", path, scanned.Err)
	}
	return scanned.Documents[0], nil
}

func actionTypesEntry(source string, entry any) (table string, values []string, err error) {
	object, _ := objectOf(entry)
	table, named := anyCase(object, "tablename").(string)
	held, listed := anyCase(object, "actiontypes").([]any)
	if !named || !listed {
		return "", nil, errs.Inputf("%s: each entry needs a TableName and a list of ActionTypes", source).
			WithHint("write %s", actionTypesShape)
	}
	for _, item := range held {
		text, isString := item.(string)
		if !isString {
			return "", nil, errs.Inputf("%s: %s's ActionTypes are not all text", source, table)
		}
		values = append(values, text)
	}
	return table, values, nil
}

// anyCase is object's value for name in any case: XDRInternals writes TableName, and
// copies of its list tableName. Only A to Z can differ, since no other letter is written
// in lower case as one of a name's.
func anyCase(object yamltext.Ordered, name string) any {
	for _, pair := range object {
		if util.ASCIILower(pair.Key) == name {
			return pair.Value
		}
	}
	return nil
}

// ActionTypeProblems is each ActionType value query compares that no table it reads has,
// placed by its line and position in the query (both from 1), with the nearest listed
// value.
func ActionTypeProblems(query string, listed ActionTypes) []jsontext.Note {
	notes := []jsontext.Note{}
	readable := listedTables(query, listed)
	if len(readable) == 0 {
		return notes
	}
	values := everyValue(listed, readable)
	named := strings.Join(readable, " or ")
	text := []rune(query)
	tokens, _ := readTokens(text)
	for index, token := range tokens {
		if token.Kind != TokenWord || token.Text != ActionTypeColumn {
			continue
		}
		for _, compared := range comparedWith(tokens, index) {
			message := unknownValue(compared.operator, literalOf(compared.value.Text), values, named)
			if message == "" {
				continue
			}
			line, position := placeAt(text, compared.value.Start)
			notes = append(notes, jsontext.Note{Line: line, Column: position, Severity: "error", Rule: ActionTypeRule, Message: message})
		}
	}
	return notes
}

// everyValue is every action type of tables, once each, in order.
func everyValue(listed ActionTypes, tables []string) []string {
	seen := map[string]bool{}
	values := []string{}
	for _, table := range tables {
		for _, held := range listed[table] {
			if !seen[held] {
				seen[held] = true
				values = append(values, held)
			}
		}
	}
	sort.Strings(values)
	return values
}

// listedTables is the tables query reads that have an ActionType column, when all of them
// are listed; none when any is not, since a value compared could be that table's.
func listedTables(query string, listed ActionTypes) []string {
	read := Referenced(query, withActionType())
	for _, name := range read {
		if _, has := listed[name]; !has {
			return nil
		}
	}
	return read
}

// withActionType is the shipped tables that have an ActionType column.
var withActionType = sync.OnceValue(func() []string {
	names := []string{}
	for _, table := range shipped() {
		if table.Has(ActionTypeColumn) {
			names = append(names, table.Name)
		}
	}
	return names
})

// comparison is an operator after ActionType, and one string it compares the column with.
type comparison struct {
	operator string
	value    Token
}

// comparedWith is the comparison after the ActionType at index: its operator and each
// string it compares, or nothing when it is not one this checks.
func comparedWith(tokens []Token, index int) []comparison {
	if index+2 >= len(tokens) {
		return nil
	}
	operator, following := tokens[index+1].Text, tokens[index+2]
	_, equals := equalsOperators[operator]
	if _, _, isPart := partOf(operator); equals || isPart {
		if following.Kind != TokenString {
			return nil
		}
		return []comparison{{operator, following}}
	}
	if _, in := inOperators[operator]; !in || following.Text != "(" {
		return nil
	}
	compared := []comparison{}
	for _, token := range inList(tokens[index+3:]) {
		compared = append(compared, comparison{operator, token})
	}
	return compared
}

// inList is the strings of an in (...) list, up to its ): none when it holds anything
// else, such as a let's name or dynamic([...]), or never closes.
func inList(tokens []Token) []Token {
	strings := []Token{}
	for _, token := range tokens {
		switch {
		case token.Text == ")":
			return strings
		case token.Kind == TokenString:
			strings = append(strings, token)
		case token.Text != ",":
			return nil
		}
	}
	return nil
}

// partOf is the test a listed value must pass for operator (startswith, !has_cs ...), and
// whether it is case sensitive; false when it is not such an operator.
func partOf(operator string) (test func(listed, value string) bool, sensitive, isPart bool) {
	name := strings.TrimPrefix(operator, "!")
	sensitive = strings.HasSuffix(name, "_cs")
	test, isPart = partOperators[strings.TrimSuffix(name, "_cs")]
	return test, sensitive, isPart
}

// unknownValue is why held is no action type of the tables named, or nothing when it is.
// An empty value is no action type meant: ActionType != "" asks whether there is one.
func unknownValue(operator, held string, values []string, named string) string {
	if held == "" {
		return ""
	}
	if test, sensitive, isPart := partOf(operator); isPart {
		for _, listed := range values {
			if sensitive && test(listed, held) || !sensitive && test(pythonLower(listed), pythonLower(held)) {
				return ""
			}
		}
		return "no action type of " + named + " " + strings.TrimPrefix(operator, "!") + ` "` + held + `"`
	}
	same := ""
	for _, listed := range values {
		if listed == held {
			return ""
		}
		if same == "" && pythonLower(listed) == pythonLower(held) {
			same = listed
		}
	}
	if same != "" && !caseSensitive(operator) {
		return ""
	}
	if same != "" {
		return `Defender writes "` + same + `": write it so, or compare with =~`
	}
	return `"` + held + `" is not an action type of ` + named + ", as Defender's schema lists them" + nearestValue(held, values)
}

// caseSensitive reports whether operator, an equality or an in, tells capitals apart.
func caseSensitive(operator string) bool {
	if sensitive, equals := equalsOperators[operator]; equals {
		return sensitive
	}
	return inOperators[operator]
}

func nearestValue(held string, values []string) string {
	if close, found := util.Closest(held, values); found && close != "" {
		return `: did you mean "` + close + `"?`
	}
	return ""
}

// literalOf is the value a Kusto string literal holds: verbatim (@"...") doubles its
// quotes, and the others escape with a backslash.
func literalOf(written string) string {
	text := []rune(written)
	if len(text) > 0 && (text[0] == 'h' || text[0] == 'H') {
		text = text[1:]
	}
	switch {
	case len(text) > 1 && text[0] == '@':
		quote := string(text[1])
		return strings.ReplaceAll(string(slice(text, 2, len(text)-1)), quote+quote, quote)
	case startsWith(text, 0, "```") || startsWith(text, 0, "~~~"):
		return string(slice(text, 3, len(text)-3))
	}
	return unescaped(slice(text, 1, len(text)-1))
}

// What Kusto reads after a backslash (asked of the emulator): these, and a character by
// its code, \uXXXX or \xXX. It refuses a query with any other.
var kustoEscapes = map[rune]rune{
	'n': '\n', 't': '\t', 'r': '\r', '\\': '\\', '"': '"', '\'': '\'',
	'a': '\a', 'b': '\b', 'f': '\f', 'v': '\v', '0': 0,
}

func unescaped(body []rune) string {
	var out strings.Builder
	for index := 0; index < len(body); {
		char := body[index]
		code, end, coded := codedAt(body, index+1)
		switch {
		case char == '\\' && coded:
			out.WriteRune(code)
			index = end
		case char == '\\' && index+1 < len(body):
			next := body[index+1]
			if escaped, known := kustoEscapes[next]; known {
				next = escaped
			}
			out.WriteRune(next)
			index += 2
		default:
			out.WriteRune(char)
			index++
		}
	}
	return out.String()
}

// codedAt is the character written by its code at index (u and four hexadecimal digits,
// or x and two), and the index after it.
func codedAt(body []rune, index int) (code rune, end int, coded bool) {
	digits := 0
	switch {
	case index < len(body) && body[index] == 'u':
		digits = 4
	case index < len(body) && body[index] == 'x':
		digits = 2
	default:
		return 0, 0, false
	}
	end = index + 1 + digits
	if end > len(body) {
		return 0, 0, false
	}
	for _, digit := range body[index+1 : end] {
		if !isHex(digit) {
			return 0, 0, false
		}
		code = code<<4 | hexValue(digit)
	}
	return code, end, true
}
