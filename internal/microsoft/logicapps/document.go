// Package logicapps checks Consumption Logic App workflows offline, runs them offline,
// asks Azure's own validation about them, and exports them. Ported from the
// LibreDevOpsHelpers LogicApps module: the offline half checks a definition against the
// contract Azure enforces, with no network, and against Logic Apps' own schema of a
// definition, corrected (WDLSchema), and runs it with mocked results to show what its
// expressions produce; the online half reads deployed workflows and asks the resource
// provider to validate a definition without deploying it.
//
//	document, err := logicapps.Load("router.json")
//	findings := logicapps.Check(document, logicapps.CheckOptions{Connections: []string{"office365"}})
//	findings = logicapps.Check(document, logicapps.CheckOptions{Schema: logicapps.WDLSchema()})
//	run, err := logicapps.Simulate(document, logicapps.SimulateOptions{Trigger: trigger, Mocks: mocks})
//
// Definitions are read keeping their keys in order (yamltext.Ordered), so a file written
// back out (defaults, export) differs from what came in only where it was changed.
package logicapps

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// Requirements: ARM access rests on Azure RBAC (Logic App Reader, or Reader), not token
// scopes.
var Requirements []microsoft.Requirement

// A definition arrives in one of three shapes, and the difference matters:
//
//   - code-view: the designer's code view, {"definition": {...}, "parameters": {...}}.
//   - arm: an ARM resource GET, {"properties": {"definition": {...}, ...}, ...}.
//   - bare: a template's bare definition, {"$schema": ..., "triggers": ..., "actions": ...}.
//
// A wrapper's parameters block holds VALUES; a bare definition's top-level parameters holds
// its DECLARATIONS. Reading one as the other is the classic round-trip trap, so the two are
// always kept apart here. A workflow definition has no top-level definition or properties
// key of its own, so telling the shapes apart is exact.
//
// Templates for Terraform's templatefile (.json.tftpl) are not JSON while they hold ${...}
// tokens; those are blanked first, so their shape can still be checked.

// TokenMark is what an unrendered ${...} becomes, so the text parses.
const TokenMark = "TFTPL_TOKEN"

// Shapes are the shapes a document arrives in.
var Shapes = []string{"code-view", "arm", "bare"}

// Document is a workflow document, unwrapped: its definition, and the values beside it.
// ParameterValues is nil for a bare definition, which has none.
type Document struct {
	Source          string
	Name            string
	Shape           string
	Definition      yamltext.Ordered
	ParameterValues yamltext.Ordered
	Text            string
}

// Declarations are the parameters the definition declares, or nil when it declares none.
func (d Document) Declarations() yamltext.Ordered { return object(get(d.Definition, "parameters")) }

// Triggers are the definition's triggers by name.
func (d Document) Triggers() yamltext.Ordered { return object(get(d.Definition, "triggers")) }

// Actions are the definition's actions by name.
func (d Document) Actions() yamltext.Ordered { return object(get(d.Definition, "actions")) }

// object is value as an ordered object, or nil when it is not one.
func object(value any) yamltext.Ordered {
	found, _ := value.(yamltext.Ordered)
	return found
}

// get is an object's value at key, or nil.
func get(value any, key string) any {
	found, _ := object(value).Get(key)
	return found
}

// text is an object's string at key, or "".
func text(value any, key string) string {
	found, _ := get(value, key).(string)
	return found
}

func has(value any, key string) bool {
	_, found := object(value).Get(key)
	return found
}

// TokenSafeJSON is text with each Terraform ${...} token blanked, so it parses as JSON.
//
// Where a token sits decides the replacement, which is why this scans rather than using a
// regex: inside a JSON string it becomes bare text, but standing alone in value position
// ("interval": ${x}) it needs quotes of its own. Escapes and brace nesting are tracked, so a
// token holding braces is one unit. $${ is templatefile's escaped literal (it renders as
// ${), so it is not a token. Logic App expressions use @{...}, so a ${...} is always a
// Terraform token here.
func TokenSafeJSON(source string) string { return tokenSafe(source, false) }

// TokenSafeJSONSameLength is text with each Terraform ${...} token blanked with as many
// characters as it has (line breaks kept), and $${ left as written, so every line and
// column is the file's: for placing what is said of a value, not for reading it.
func TokenSafeJSONSameLength(source string) string { return tokenSafe(source, true) }

func tokenSafe(source string, sameLength bool) string {
	var out strings.Builder
	inString := false
	for index := 0; index < len(source); {
		char := source[index]
		if inString && char == '\\' && index+1 < len(source) {
			out.WriteString(source[index : index+2]) // an escape carries its next character
			index += 2
			continue
		}
		if char == '"' {
			inString = !inString
			out.WriteByte(char)
			index++
			continue
		}
		if strings.HasPrefix(source[index:], "$${") {
			if sameLength {
				out.WriteString("$${")
			} else {
				out.WriteString("${")
			}
			index += 3
			continue
		}
		if strings.HasPrefix(source[index:], "${") {
			if end := tokenEnd(source, index+1); end >= 0 {
				out.WriteString(blank(source[index:end+1], inString, sameLength))
				index = end + 1
				continue
			}
		}
		out.WriteByte(char)
		index++
	}
	return out.String()
}

// blank is what a token is blanked with: the mark, or as many characters as it has.
func blank(token string, inString, sameLength bool) string {
	if !sameLength {
		if inString {
			return TokenMark
		}
		return `"` + TokenMark + `"`
	}
	blanked := make([]rune, 0, len(token))
	for _, char := range token {
		if char == '\n' {
			blanked = append(blanked, '\n')
		} else {
			blanked = append(blanked, '_')
		}
	}
	if inString {
		return string(blanked)
	}
	return `"` + string(blanked[1:len(blanked)-1]) + `"`
}

// tokenEnd is the index of the brace that closes the one at opening, or -1.
func tokenEnd(source string, opening int) int {
	depth := 0
	for position := opening; position < len(source); position++ {
		switch source[position] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return position
			}
		}
	}
	return -1
}

// Load reads and unwraps the document at path (.json or .json.tftpl).
//
// The file is read as Python reads a text file (textfiles.Decode): a byte order mark is
// passed over, and each line ending is a line feed in Text, so a line and a place in the
// text are counted as the Python ldo counts them, and what is written from Text has the
// line endings the Python writes. A file the system will not give is refused in Python's
// words for why. One that is not UTF-8 the Python does not catch: it is the *Unhandled
// its UnicodeDecodeError is.
func Load(path string) (Document, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Document{}, errs.Inputf("Logic App definition file not found: %s", path)
	}
	if err != nil {
		return Document{}, errs.Inputf("cannot read %s: %s", path, textfiles.OSFault(err, path))
	}
	source, fault := textfiles.Decode(data)
	if fault != "" {
		return Document{}, raise("UnicodeDecodeError", "%s", fault)
	}
	return Parse(source, path, WorkflowNameFrom(path))
}

// Parse unwraps a document already read, from source (a path, or <string>).
//
// The text is read as Python's json reads it: text that is not JSON is refused in Python's
// words, a key given twice stays where it first stood and holds what it was last given,
// and NaN and Infinity are read. Every number that is one is kept as text (a
// json.Number), a whole number as written and any other as Python writes the float it is
// (1.50 is 1.5, 1E2 is 100.0), so a definition is written back as the Python writes it
// by whatever writes it; NaN and the infinities, which JSON has no number for, are
// float64.
func Parse(source, from, defaultName string) (Document, error) {
	if util.PythonStrip(source) == "" {
		return Document{}, errs.Inputf("Logic App definition %s is empty", from)
	}
	parsed, err := jsontext.Loads(TokenSafeJSON(source))
	if err != nil {
		return Document{}, errs.Inputf("Logic App definition %s is not JSON: %v", from, err)
	}
	root, ok := floatsSpelt(parsed).(yamltext.Ordered)
	if !ok {
		return Document{}, errs.Inputf("Logic App definition %s is not a JSON object", from)
	}
	document := Document{Source: from, Name: defaultName, Text: source}
	if name, ok := get(root, "name").(string); ok {
		document.Name = name
	}
	properties := object(get(root, "properties"))
	switch {
	case object(get(properties, "definition")) != nil:
		document.Shape, document.Definition, document.ParameterValues = "arm", object(get(properties, "definition")), object(get(properties, "parameters"))
	case object(get(root, "definition")) != nil:
		document.Shape, document.Definition, document.ParameterValues = "code-view", object(get(root, "definition")), object(get(root, "parameters"))
	default:
		document.Shape, document.Definition = "bare", root
	}
	return document, nil
}

// floatsSpelt is a value read by jsontext.Loads with each float that is a number written
// as Python writes it, and kept as that text (a json.Number). Two things write a
// definition back with encoding/json, which writes a float64 its own way (1.0 as 1, 1e16
// as 10000000000000000): the JSON output of a command (render.JSONText) and the body of a
// request (httpx). Text passes through both as it stands, and jsontext.Dumps, core/value
// and the simulator read it as the float it is.
func floatsSpelt(found any) any {
	switch held := found.(type) {
	case yamltext.Ordered:
		for index := range held {
			held[index].Value = floatsSpelt(held[index].Value)
		}
	case []any:
		for index := range held {
			held[index] = floatsSpelt(held[index])
		}
	case float64:
		if !math.IsNaN(held) && !math.IsInf(held, 0) {
			return json.Number(jsontext.Float(held))
		}
	}
	return found
}

// WorkflowNameFrom is router for router.json or router.json.tftpl.
func WorkflowNameFrom(path string) string {
	name := filepath.Base(path)
	for _, suffix := range []string{".tftpl", ".json"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return name
}

// ActionNode is one action, wherever it sits: Path names it through its containers.
//
// Siblings is the collection the action is declared in, which holds the only actions its
// runAfter may name. Path cannot tell you that: an If's two branches, and a Switch's cases,
// all take their container's path. Parents names the actions it sits inside, outermost
// first (names are unique across a workflow), and Keys are the keys leading to it from the
// collection ActionNodes was given (Switch, cases, high, actions, Page).
type ActionNode struct {
	Name     string
	Path     string
	Action   yamltext.Ordered
	Siblings yamltext.Ordered
	Parents  []string
	Keys     []string
}

// ActionNodes is every action, however deeply nested, each with its full path.
//
// The workflow language nests actions: a Scope, Foreach and Until carry actions; an If
// adds else.actions; a Switch carries cases.<name>.actions and default.actions. Reading
// only the top level sees a fraction of the workflow.
func ActionNodes(actions yamltext.Ordered, prefix string) []ActionNode {
	return nodesIn(actions, prefix, []string{}, []string{})
}

func nodesIn(actions yamltext.Ordered, prefix string, parents, keys []string) []ActionNode {
	var found []ActionNode
	for _, pair := range actions {
		action := object(pair.Value)
		if action == nil {
			continue
		}
		path := pair.Key
		if prefix != "" {
			path = prefix + "/" + pair.Key
		}
		own := extended(keys, pair.Key)
		found = append(found, ActionNode{Name: pair.Key, Path: path, Action: action, Siblings: actions, Parents: parents, Keys: own})
		for _, held := range containersOf(action) {
			found = append(found, nodesIn(held.actions, path, extended(parents, pair.Key), extended(own, held.keys...))...)
		}
	}
	return found
}

// extended is keys with more after them, in a list of its own.
func extended(keys []string, more ...string) []string {
	longer := make([]string, 0, len(keys)+len(more))
	return append(append(longer, keys...), more...)
}

// container is a collection of actions an action holds, with the keys leading to it.
type container struct {
	actions yamltext.Ordered
	keys    []string
}

// containersOf is the collections of actions an action holds, each with the keys leading
// to it: its own, an If's else, a Switch's default, then each case.
func containersOf(action yamltext.Ordered) []container {
	found := []container{{object(get(action, "actions")), []string{"actions"}}}
	for _, branch := range []string{"else", "default"} {
		if node := object(get(action, branch)); node != nil {
			found = append(found, container{object(get(node, "actions")), []string{branch, "actions"}})
		}
	}
	for _, pair := range object(get(action, "cases")) {
		if node := object(pair.Value); node != nil {
			found = append(found, container{object(get(node, "actions")), []string{"cases", pair.Key, "actions"}})
		}
	}
	return found
}
