package logicapps

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

func TestTerraformTokensAreBlankedWhereverTheySit(t *testing.T) {
	got := TokenSafeJSON(`{"a": ${x}, "b": "p-${y}-q", "c": "\"${z}\"", "d": "$${kept}", "e": ${ {nested} }}`)
	want := `{"a": "TFTPL_TOKEN", "b": "p-TFTPL_TOKEN-q", "c": "\"TFTPL_TOKEN\"", "d": "${kept}", "e": "TFTPL_TOKEN"}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestShapesAndNames(t *testing.T) {
	arm, err := Parse(`{"name": "flow", "properties": {"definition": {"triggers": {}}, "parameters": {"a": {"value": 1}}}}`, "x", "fallback")
	if err != nil || arm.Shape != "arm" || arm.Name != "flow" || len(arm.ParameterValues) != 1 {
		t.Errorf("%+v %v", arm, err)
	}
	bare, _ := Parse(`{"parameters": {"a": {"type": "String"}}}`, "x", "fallback")
	if bare.Shape != "bare" || bare.Name != "fallback" || bare.ParameterValues != nil || len(bare.Declarations()) != 1 {
		t.Errorf("%+v", bare)
	}
	for _, text := range []string{"", "  ", "{", "[1]"} {
		if _, err := Parse(text, "x", ""); !errs.Is(err, errs.Input) {
			t.Errorf("%q: %v", text, err)
		}
	}
	if WorkflowNameFrom("/a/router.json.tftpl") != "router" {
		t.Error(WorkflowNameFrom("/a/router.json.tftpl"))
	}
}

func TestNestedActionsAreAllFound(t *testing.T) {
	document, _ := Parse(`{"actions": {"If": {"type": "If", "actions": {"Yes": {}}, "else": {"actions": {"No": {}}}},
		"Switch": {"type": "Switch", "cases": {"one": {"actions": {"One": {}}}}, "default": {"actions": {"Other": {}}}}, "skip": 1}}`, "x", "")
	var paths []string
	for _, node := range ActionNodes(document.Actions(), "") {
		paths = append(paths, node.Path)
	}
	if strings.Join(paths, ",") != "If,If/Yes,If/No,Switch,Switch/Other,Switch/One" {
		t.Error(paths)
	}
}

func TestACycleHasNoDeployOrder(t *testing.T) {
	call := func(target string) string {
		return `{"definition": {"actions": {"Call": {"type": "Workflow", "inputs": {"host": {"workflow": {"id": "/x/workflows/` + target + `"}}}}}}}`
	}
	a, _ := Parse(call("b"), "a.json", "a")
	b, _ := Parse(call("a"), "b.json", "b")
	if _, err := DeployOrder([]Document{a, b}); !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "cycle: a, b") {
		t.Errorf("%v", err)
	}
	if _, err := DeployOrder([]Document{a, a}); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
	if _, err := RewriteReferences("x", [][2]string{{"", "y"}}); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
}

func TestSecureParametersAreNeverCopied(t *testing.T) {
	document, _ := Parse(`{"definition": {"parameters": {"secret": {"type": "SecureString"}, "kept": {"type": "String", "defaultValue": "old"}}},
		"parameters": {"secret": {"value": "hunter2"}, "kept": {"value": "new"}}}`, "x", "")
	definition, added, _ := WithParameterDefaults(document, false)
	if added != 0 || strings.Contains(fmtJSON(definition), "hunter2") {
		t.Errorf("%d %s", added, fmtJSON(definition))
	}
	definition, added, _ = WithParameterDefaults(document, true)
	if added != 1 || !strings.Contains(fmtJSON(definition), `"defaultValue": "new"`) {
		t.Errorf("%d %s", added, fmtJSON(definition))
	}
}

func fmtJSON(value any) string { return jsontext.Dumps(value, 0) }

func TestEachBranchIsItsOwnCollectionThoughItSharesThePath(t *testing.T) {
	actions := objectOf(t, `{
		"If": {"type": "If", "actions": {"Yes": {"type": "Compose"}}, "else": {"actions": {"No": {"type": "Compose"}}}},
		"After": {"type": "Compose"}}`)
	siblings, parents := map[string]string{}, map[string]string{}
	for _, node := range ActionNodes(actions, "") {
		names := node.Siblings.Keys()
		sort.Strings(names)
		siblings[node.Path] = strings.Join(names, ",")
		parents[node.Path] = strings.Join(node.Parents, ",")
	}
	if want := map[string]string{"If": "", "If/Yes": "If", "If/No": "If", "After": ""}; !reflect.DeepEqual(parents, want) {
		t.Errorf("%v", parents)
	}
	if want := map[string]string{"If": "After,If", "If/Yes": "Yes", "If/No": "No", "After": "After,If"}; !reflect.DeepEqual(siblings, want) {
		t.Errorf("%v", siblings)
	}
}

func TestEachActionKnowsTheKeysLeadingToIt(t *testing.T) {
	actions := objectOf(t, `{
		"If": {"type": "If", "actions": {"Yes": {"type": "Compose"}}, "else": {"actions": {"No": {"type": "Compose"}}}},
		"Switch": {"type": "Switch",
			"cases": {"high": {"actions": {"Page": {"type": "Compose"}}}, "broken": 1},
			"default": {"actions": {"Log": {"type": "Compose"}}}}}`)
	keys := map[string]string{}
	for _, node := range ActionNodes(actions, "") {
		keys[node.Name] = strings.Join(node.Keys, " ")
	}
	want := map[string]string{
		"If":     "If",
		"Yes":    "If actions Yes",
		"No":     "If else actions No",
		"Switch": "Switch",
		"Log":    "Switch default actions Log",
		"Page":   "Switch cases high actions Page",
	}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("%v", keys)
	}
}

func TestTokensBlankedToTheirOwnLengthKeepEveryLineAndColumn(t *testing.T) {
	source := "{\"a\": ${x}, \"b\": \"p-${y.z}-q\", \"c\": \"$${kept}\", \"d\": ${ {\n  nested\n} }, \"\u00e9\": \"${\u00e9\u00e9}\"}"
	want := "{\"a\": \"__\", \"b\": \"p-______-q\", \"c\": \"$${kept}\", \"d\": \"___\n________\n__\", \"\u00e9\": \"_____\"}"
	got := TokenSafeJSONSameLength(source)
	if got != want || len([]rune(got)) != len([]rune(source)) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// Python's json keeps a repeated key where it first stood, holding what it was last given,
// so an action written twice is one action: checked once, and run once.
func TestAKeyWrittenTwiceHoldsWhatItWasLastGiven(t *testing.T) {
	document, err := Parse(`{"name": "first", "triggers": {}, "actions": {"A": {"type": "Compose", "inputs": 1}, "B": {"type": "Compose"},
		"A": {"type": "Query", "inputs": {"from": "@item()"}, "inputs": {"where": 1}}}, "name": "last", "list": [{"a": 1, "a": 2}], "none": {}}`, "<string>", "")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"A": {"type": "Query", "inputs": {"where": 1}}, "B": {"type": "Compose"}}`
	if got := fmtJSON(document.Actions()); got != want {
		t.Errorf("actions = %s, want %s", got, want)
	}
	if document.Name != "last" {
		t.Errorf("name = %q, want last", document.Name)
	}
	if got := fmtJSON(get(document.Definition, "list")); got != `[{"a": 2}]` {
		t.Errorf("list = %s", got)
	}
	if none, ok := get(document.Definition, "none").(yamltext.Ordered); !ok || none == nil || len(none) != 0 {
		t.Errorf("none = %#v, want an empty object", get(document.Definition, "none"))
	}
	var paths []string
	for _, node := range ActionNodes(document.Actions(), "") {
		paths = append(paths, node.Path)
	}
	if !reflect.DeepEqual(paths, []string{"A", "B"}) {
		t.Errorf("paths = %v", paths)
	}
	problems := ActionProblems(document.Actions())
	if len(problems) != 1 || problems[0].Message != "A (Query) has no inputs.from, which its type needs" {
		t.Errorf("problems = %+v", problems)
	}
}

func TestADocumentIsReadFromItsFile(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "router.json.tftpl")
	text := "\ufeff" + `{"triggers": {"manual": {"type": "Request"}}, "actions": {}, "tag": ${tag}}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if document.Name != "router" || document.Source != path || document.Shape != "bare" {
		t.Errorf("document = %q from %q, %s", document.Name, document.Source, document.Shape)
	}
	if strings.HasPrefix(document.Text, "\ufeff") {
		t.Error("the byte order mark is still at the front of the text")
	}
	if got := fmtJSON(document.Triggers()); got != `{"manual": {"type": "Request"}}` {
		t.Errorf("triggers = %s", got)
	}
	if got := fmtJSON(get(document.Definition, "tag")); got != `"TFTPL_TOKEN"` {
		t.Errorf("tag = %s", got)
	}
}

func TestAFileThatCannotBeReadIsAnInputError(t *testing.T) {
	directory := t.TempDir()
	missing := filepath.Join(directory, "absent.json")
	if _, err := Load(missing); !errs.Is(err, errs.Input) || err.Error() != "Logic App definition file not found: "+missing {
		t.Errorf("a missing file: %v", err)
	}
	if _, err := Load(directory); !errs.Is(err, errs.Input) || !strings.HasPrefix(err.Error(), "cannot read "+directory+": ") {
		t.Errorf("a directory: %v", err)
	}
}
