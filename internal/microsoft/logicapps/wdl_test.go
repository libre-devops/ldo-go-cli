package logicapps

import (
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Twins of the Python's tests/microsoft/logicapps/test_wdl.py: Logic Apps' own schema of a
// workflow definition, as Microsoft publishes it under the MIT licence, corrected and
// shipped with Microsoft's notice.

// schemaMessages is what the schema says of a definition.
func schemaMessages(definition any) []string {
	messages := []string{}
	for _, problem := range WDLSchema().Check(definition) {
		messages = append(messages, problem.Message)
	}
	return messages
}

// definitionWith is the code view fixture's definition, holding the actions given as JSON
// text in place of its own.
func definitionWith(t *testing.T, actions string) any {
	t.Helper()
	definition := get(decoded(t, fixture(t, "code-view.json")), "definition")
	return put(definition, decoded(t, actions), "actions")
}

func TestTheFileSaysWhatItIsAndCarriesMicrosoftsNoticeInFull(t *testing.T) {
	document, ok := WDLDocument().(yamltext.Ordered)
	if !ok {
		t.Fatalf("the schema is %T, not an object", WDLDocument())
	}
	if keys := document.Keys(); !reflect.DeepEqual(keys[:2], []string{"$schema", "$comment"}) {
		t.Errorf("the first keys are %v", keys[:2])
	}
	if has(document, "$id") { // it is not Microsoft's file, at Microsoft's address
		t.Error("the schema has Microsoft's $id")
	}
	comment := text(document, "$comment")
	notice := strings.TrimSpace(fixture(t, "microsoft-mit-licence.txt"))
	if !strings.HasPrefix(comment, WDLName+" (2016-06-01)") {
		t.Errorf("the comment starts %.80q", comment)
	}
	if !strings.HasSuffix(comment, notice) || !strings.Contains(comment, "Copyright (c) 2026 Microsoft Corporation") {
		t.Errorf("the comment does not end with Microsoft's notice in full:\n%s", comment)
	}
	read, err := jsontext.Loads(WDLText())
	if err != nil || !reflect.DeepEqual(read, WDLDocument()) {
		t.Errorf("the text is not the document (%v)", err)
	}
	if WDLFile != "workflow-definition.schema.json" {
		t.Errorf("the file is %s", WDLFile)
	}
}

func TestItIsReadOnce(t *testing.T) {
	first, again := WDLSchema(), WDLSchema()
	if first != again {
		t.Error("the schema was read twice")
	}
	if WDLSchema().Name != WDLName {
		t.Errorf("the schema is called %s", WDLSchema().Name)
	}
}

func TestARealDefinitionPasses(t *testing.T) {
	definition := get(decoded(t, fixture(t, "code-view.json")), "definition")
	if messages := schemaMessages(definition); len(messages) != 0 {
		t.Errorf("got %q", messages)
	}
}

func TestValuesInLowerCaseAndExpressionsForNumbersAreTaken(t *testing.T) {
	definition := definitionWith(t, `{
		"Call": {"type": "Http", "inputs": {"method": "GET", "uri": "https://x",
			"retryPolicy": {"type": "none", "count": "@parameters('retries')"}}},
		"Set": {"type": "InitializeVariable", "inputs": {"variables": [{"name": "v", "type": "array"}]}}}`)
	if messages := schemaMessages(definition); len(messages) != 0 {
		t.Errorf("got %q", messages)
	}
}

func TestAManagedIdentitySignsInAndJavaScriptRuns(t *testing.T) {
	definition := definitionWith(t, `{
		"Call": {"type": "Http", "inputs": {"method": "GET", "uri": "https://x",
			"authentication": {"type": "ManagedServiceIdentity", "audience": "https://graph.microsoft.com"}}},
		"Code": {"type": "JavaScriptCode", "inputs": {"code": "return 1;"}}}`)
	if messages := schemaMessages(definition); len(messages) != 0 {
		t.Errorf("got %q", messages)
	}
	want := []string{"actions.Code.inputs: has no code, which it needs (The JavaScript to run)"}
	if messages := schemaMessages(definitionWith(t, `{"Code": {"type": "JavaScriptCode", "inputs": {}}}`)); !reflect.DeepEqual(messages, want) {
		t.Errorf("got %q", messages)
	}
}

func TestActionsInsideLoopsConditionsSwitchesAndScopesAreChecked(t *testing.T) {
	wrong := `{"Inner": {"type": "Htpp"}}`
	containers := []struct{ name, container, inner string }{
		{"Loop", `{"type": "Foreach", "foreach": "@x", "actions": ` + wrong + `}`, "actions"},
		{"When", `{"type": "If", "expression": {}, "actions": {}, "else": {"actions": ` + wrong + `}}`, "else.actions"},
		{"Pick", `{"type": "Switch", "expression": "@x", "cases": {"A": {"case": "a", "actions": ` + wrong + `}}}`, "cases.A.actions"},
		{"Wait", `{"type": "Until", "expression": "@x", "limit": {}, "actions": ` + wrong + `}`, "actions"},
		{"Try", `{"type": "Scope", "actions": ` + wrong + `}`, "actions"},
	}
	for _, found := range containers {
		messages := schemaMessages(definitionWith(t, `{"`+found.name+`": `+found.container+`}`))
		if len(messages) != 1 {
			t.Errorf("%s: got %q", found.name, messages)
			continue
		}
		start := "actions." + found.name + "." + found.inner + ".Inner.type: Htpp is not one of"
		if !strings.HasPrefix(messages[0], start) || !strings.HasSuffix(messages[0], "did you mean Http?") {
			t.Errorf("%s: got %s", found.name, messages[0])
		}
	}
}
