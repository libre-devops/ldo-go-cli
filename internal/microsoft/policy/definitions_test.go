package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	auditRule   = `{"if": {"field": "type", "equals": "Microsoft.Storage/storageAccounts"}, "then": {"effect": "audit"}}`
	effectParam = `{"type": "String", "allowedValues": ["Audit", "Deny"], "defaultValue": "Audit"}`
)

// write is content in a file named name in a new folder.
func write(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAPortalExportGivesItsNameModeParametersAndRule(t *testing.T) {
	export := `{
  "id": "/providers/Microsoft.Authorization/policyDefinitions/abc",
  "name": "abc",
  "properties": {
    "displayName": "Audit storage",
    "mode": "all",
    "parameters": {
      "effect": ` + effectParam + `
    },
    "policyRule": {
      "if": {
        "field": "type",
        "equals": "Microsoft.Storage/storageAccounts"
      },
      "then": {"effect": "audit"}
    }
  }
}`
	found, err := LoadDefinition(write(t, "export.json", export))
	if err != nil {
		t.Fatal(err)
	}
	if found.Name != "abc" || found.Mode != "All" || found.DisplayName != "Audit storage" ||
		found.ID != "/providers/Microsoft.Authorization/policyDefinitions/abc" {
		t.Errorf("%+v", found)
	}
	if compactJSON(found.Parameters) != compactJSON(obj(t, `{"effect": `+effectParam+`}`)) ||
		compactJSON(found.Rule) != compactJSON(obj(t, auditRule)) {
		t.Errorf("%s %s", compactJSON(found.Parameters), compactJSON(found.Rule))
	}
	if where := found.Where("if"); !strings.HasSuffix(where, "export.json:11:13") {
		t.Errorf("where: %s", where)
	}
}

func TestPropertiesAloneAreNamedByTheirFile(t *testing.T) {
	found, err := LoadDefinition(write(t, "my-rule.json", `{"mode": "Indexed", "policyRule": `+auditRule+`}`))
	if err != nil || found.Name != "my-rule" || found.Mode != "Indexed" || !found.ModeGiven {
		t.Errorf("%+v %v", found, err)
	}
}

func TestARuleAloneIsIndexedAsAzureReadsANullMode(t *testing.T) {
	found, err := LoadDefinition(write(t, "rule.yaml", "if:\n  field: type\n  equals: x\nthen:\n  effect: audit\n"))
	if err != nil {
		t.Fatal(err)
	}
	if found.Mode != "Indexed" || found.ModeGiven {
		t.Errorf("mode: %s %v", found.Mode, found.ModeGiven)
	}
	if where := found.Where("if", "equals"); !strings.HasSuffix(where, "rule.yaml:3:11") {
		t.Errorf("where: %s", where)
	}
	if where := found.Where("nowhere"); !strings.HasSuffix(where, "rule.yaml:1:1") {
		t.Errorf("where: %s", where)
	}
}

func TestWhereWithoutAFileIsTheSource(t *testing.T) {
	found, err := DefinitionFrom(doc(t, `{"policyRule": `+auditRule+`}`), "pasted", "", nil)
	if err != nil || found.Where("if") != "pasted" {
		t.Errorf("%v %v", found, err)
	}
}

func TestWhatIsNotADefinitionIsRefused(t *testing.T) {
	for document, message := range map[string]string{
		`[]`:                         "is not a JSON object",
		`{"displayName": "x"}`:       "holds no policy rule",
		`{"policyRule": {"if": {}}}`: "needs an if and a then",
		`{"mode": "Microsoft.Kubernetes.Data", "policyRule": ` + auditRule + `}`: "evaluated by its resource provider",
		`{"mode": 3, "policyRule": ` + auditRule + `}`:                           "mode 3 is evaluated by its resource provider",
		`{"parameters": [], "policyRule": ` + auditRule + `}`:                    "parameters is not an object",
		`{"parameters": {"a": 1}, "policyRule": ` + auditRule + `}`:              "parameter a is not an object",
	} {
		_, err := DefinitionFrom(doc(t, document), "d.json", "", nil)
		inputError(t, err, message)
	}
}

func TestTextThatCannotBeReadSaysWhichFile(t *testing.T) {
	for name, text := range map[string]string{"broken.json": `{"policyRule": `, "broken.yaml": "if: [", "noext": "[1, "} {
		_, err := LoadDefinition(write(t, name, text))
		inputError(t, err, name)
	}
	_, err := LoadDefinition(filepath.Join(t.TempDir(), "missing.json"))
	inputError(t, err, "cannot read")
}

func TestYAMLIsReadWhenItIsNotJSON(t *testing.T) {
	document, places, err := ReadDocument("a: 1\n", "stdin")
	if err != nil || compactJSON(document) != `{"a":1}` || places == nil {
		t.Fatalf("%v %v", document, err)
	}
	if line, column, _ := places([]any{"a"}); line != 1 || column != 4 {
		t.Errorf("place: %d:%d", line, column)
	}
	if _, _, err := ReadDocument("{broken", "stdin"); err == nil {
		t.Error("text that starts as JSON is read as JSON only")
	}
}

func TestParametersTakeGivenValuesThenDefaults(t *testing.T) {
	found, err := DefinitionFrom(doc(t, `{"parameters": {"effect": `+effectParam+`, "Tags": {"type": "Array"}}, "policyRule": `+
		auditRule+`}`), "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	values, err := ResolveParameters(found, obj(t, `{"tags": ["a"]}`))
	if err != nil || compactJSON(values) != `{"effect":"Audit","Tags":["a"]}` {
		t.Errorf("%s %v", compactJSON(values), err)
	}
}

func TestParameterValuesAreCheckedAsAzureChecksAnAssignment(t *testing.T) {
	found, err := DefinitionFrom(doc(t, `{"name": "d", "parameters": {"effect": `+effectParam+`, "count": {"type": "Integer"}, `+
		`"tags": {"type": "Array", "defaultValue": []}, "on": {"type": "Boolean", "defaultValue": true}, `+
		`"when": {"type": "DateTime", "defaultValue": "x"}, `+
		`"zones": {"type": "Array", "allowedValues": ["1", "2", "3"], "defaultValue": []}}, "policyRule": `+auditRule+`}`), "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for given, message := range map[string]string{
		`{"tags": []}`:                           "needs a value for count, which has no default",
		`{"count": 1, "other": 1}`:               "has no parameter other",
		`{"count": "one"}`:                       "parameter count is a Integer, not 'one'",
		`{"count": 1, "effect": "audit"}`:        `d: "audit" is not an allowed value of effect`,
		`{"count": 1, "on": "yes"}`:              "parameter on is a Boolean",
		`{"count": 1, "tags": {}}`:               "parameter tags is a Array",
		`{"count": true}`:                        "parameter count is a Integer, not True",
		`{"count": 1, "when": ["a"]}`:            "parameter when is a DateTime",
		`{"count": 1, "other": 1, "b": 2}`:       "has no parameter b, other",
		`{"count": 1, "zones": ["1", "4"]}`:      `d: "4" is not an allowed value of zones`,
		`{"count": 1, "zones": ["4", "1", "5"]}`: `d: "4", "5" are not allowed values of zones`,
	} {
		_, err := ResolveParameters(found, obj(t, given))
		inputError(t, err, message)
	}
}

func TestAListMayHoldAnyOfItsAllowedValues(t *testing.T) {
	for _, zones := range []string{`[]`, `["2"]`, `["3","1"]`, `["1","2","3"]`} {
		found, err := DefinitionFrom(doc(t, `{"parameters": {"zones": {"type": "Array", "allowedValues": ["1", "2", "3"], "defaultValue": `+
			zones+`}}, "policyRule": `+auditRule+`}`), "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, given := range []string{`{}`, `{"zones": ` + zones + `}`} {
			if values, err := ResolveParameters(found, obj(t, given)); err != nil || compactJSON(values) != `{"zones":`+zones+`}` {
				t.Errorf("%s with a default of %s: %s %v", given, zones, compactJSON(values), err)
			}
		}
	}
}

func TestAnEmptyListOfAllowedValuesLimitsNothing(t *testing.T) {
	found, err := DefinitionFrom(doc(t, `{"parameters": {"member": {"type": "String", "allowedValues": [], "defaultValue": "Administrator"}}, `+
		`"policyRule": `+auditRule+`}`), "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for given, want := range map[string]string{`{}`: `{"member":"Administrator"}`, `{"member": "ana"}`: `{"member":"ana"}`} {
		if values, err := ResolveParameters(found, obj(t, given)); err != nil || compactJSON(values) != want {
			t.Errorf("%s: %s %v", given, compactJSON(values), err)
		}
	}
}

func TestAllowedValuesThatAreListsAreEachAWholeValue(t *testing.T) {
	found, err := DefinitionFrom(doc(t, `{"parameters": {"pairs": {"type": "Array", "allowedValues": [["1", "2"], ["2", "3"]]}}, "policyRule": `+
		auditRule+`}`), "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveParameters(found, obj(t, `{"pairs": ["2", "3"]}`)); err != nil {
		t.Error(err)
	}
	_, err = ResolveParameters(found, obj(t, `{"pairs": ["1", "3"]}`))
	inputError(t, err, `"1", "3" are not allowed values of pairs`)
}

func TestValuesFromTheCommandLineReadAsJSONUnlessTextIsWanted(t *testing.T) {
	for _, item := range []struct {
		text, spec, want string
	}{
		{`["a", "b"]`, `{"type": "Array"}`, `["a","b"]`},
		{"3", "", "3"},
		{"3", `{"type": "String"}`, `"3"`},
		{"Deny", "{}", `"Deny"`},
	} {
		var spec object
		if item.spec != "" {
			spec = obj(t, item.spec)
		}
		if found := compactJSON(ParameterValue(item.text, spec)); found != item.want {
			t.Errorf("%s: %s, want %s", item.text, found, item.want)
		}
	}
}

func TestParameterFilesInEveryShape(t *testing.T) {
	for document, want := range map[string]string{
		`{"a": 1}`:                            `{"a":1}`,
		`{"parameters": {"a": {"value": 2}}}`: `{"a":2}`,
		`{"a": {"value": 3, "other": 1}}`:     `{"a":{"value":3,"other":1}}`,
	} {
		found, err := GivenParameters(doc(t, document), "p.json")
		if err != nil || compactJSON(found) != want {
			t.Errorf("%s: %s %v", document, compactJSON(found), err)
		}
	}
	_, err := GivenParameters(doc(t, `[1]`), "p.json")
	inputError(t, err, "an object of names and values")
}
