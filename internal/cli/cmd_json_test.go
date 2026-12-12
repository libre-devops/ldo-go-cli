package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

// The twin of the Python ldo's tests/cli/commands/test_json_files.py, test for test, with
// what only this build can get wrong (how cobra reads the command line) after them.

const (
	jsonDocument = `{"value": [{"id": "1", "displayName": "Ana", "tags": []}], "count": 1, "city": "Zürich"}`
	jsonRule     = `{"display_name": "Certutil download", "query": "DeviceProcessEvents\n| where FileName =~ \"certutil.exe\"", ` +
		`"alert": {"severity": "medium", "mitre": [{"tactic": "CommandAndControl"}, {"tactic": "Execution"}]}}`
	ruleQuery = "DeviceProcessEvents\n| where FileName =~ \"certutil.exe\""
	mergeBase = `{"rule": {"frequency": "PT1H", "severity": "medium"}, "actions": [{"name": "a", "v": 1}]}`
)

// documentFile writes text to name under folder, making the folders on the way, and is
// its path.
func documentFile(t *testing.T, folder, name, text string) string {
	t.Helper()
	path := filepath.Join(folder, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// problem is the error a command ended with, and its hint, as stderr has them.
func problem(stderr string) (message, hint string) {
	for _, line := range strings.Split(stderr, "\n") {
		if text, found := strings.CutPrefix(line, "error: "); found {
			message = text
		}
		if text, found := strings.CutPrefix(line, "hint: "); found {
			hint = text
		}
	}
	return message, hint
}

// records is -o json's output: a list of records.
func records(t *testing.T, stdout string) []map[string]any {
	t.Helper()
	var found []map[string]any
	if err := json.Unmarshal([]byte(stdout), &found); err != nil {
		t.Fatalf("not a list of records: %v\n%s", err, stdout)
	}
	return found
}

// sameValue fails the test unless got is the JSON value want is, key order aside.
func sameValue(t *testing.T, got string, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(got), &a); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("the test's own JSON is wrong: %v\n%s", err, want)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// show ----------------------------------------------------------------------------------

func TestJSONFromStdinIsIndentedAndPlainWhenPiped(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = jsonDocument
	want := "{\n  \"value\": [\n    {\n      \"id\": \"1\",\n      \"displayName\": \"Ana\",\n      \"tags\": []\n    }\n  ],\n" +
		"  \"count\": 1,\n  \"city\": \"Zürich\"\n}\n"
	if out := h.ok("json", "show"); out != want {
		t.Errorf("%q", out)
	}
}

func TestJSONColourCanBeForcedAndChangesNothingButColour(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = jsonDocument
	out := h.ok("json", "show", "--colour", "--sort-keys")
	contains(t, out, "\x1b[")
	want := "{\n  \"city\": \"Zürich\",\n  \"count\": 1,\n  \"value\": [\n    {\n      \"displayName\": \"Ana\",\n      \"id\": \"1\",\n" +
		"      \"tags\": []\n    }\n  ]\n}\n"
	if plain := colour.Strip(out); plain != want {
		t.Errorf("%q", plain)
	}
}

func TestJSONLinesComeOutOneDocumentEachAndCompact(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "{\"a\": 1}\n\n{\"b\": [1, 2]}\n"
	if out := h.ok("json", "show", "--compact"); out != "{\"a\":1}\n{\"b\":[1,2]}\n" {
		t.Errorf("%q", out)
	}
}

func TestAJSONFileIsReadAndItsIndentChosen(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	path := documentFile(t, folder, "users.json", `{"a": {"b": 1}}`)
	if out := h.ok("json", "show", path, "--indent", "4"); out != "{\n    \"a\": {\n        \"b\": 1\n    }\n}\n" {
		t.Errorf("%q", out)
	}
	message, _ := problem(h.fails(1, "json", "show", filepath.Join(folder, "nope.json")))
	if !strings.HasPrefix(message, "no such file") {
		t.Errorf("%q", message)
	}
}

func TestBadJSONSaysWhereItBrokeAndWhetherRepairingWouldHelp(t *testing.T) {
	cases := map[string]struct{ text, message, hint string }{
		"hopeless": {`{"a": 1,,}`, "not JSON: Expecting property name", "but more than that is wrong"},
		"garbage":  {"{\"a\": 1}\nnot json\n", "not JSON: Expecting value at line 2", ""},
		"nan":      {`{"a": NaN}`, "not JSON: NaN at line 1, column 7", "--repair fixes NaN and Infinity,"},
		"comment":  {"{// note\n}", "not JSON:", "--repair fixes comments, and notes each fix"},
		"empty":    {"   \n", "the input is empty", ""},
	}
	for name, c := range cases {
		h := newHarness(t, nil)
		h.stdin = c.text
		message, hint := problem(h.fails(1, "json", "show"))
		if !strings.HasPrefix(message, c.message) {
			t.Errorf("%s: %q", name, message)
		}
		if (c.hint == "") != (hint == "") || !strings.Contains(hint, c.hint) {
			t.Errorf("%s: the hint is %q", name, hint)
		}
	}
}

func TestABadJSONFileIsNamedInTheError(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "bad.json", "{'a': 1}")
	if message, _ := problem(h.fails(1, "json", "show", path)); !strings.HasPrefix(message, path+": not JSON") {
		t.Errorf("%q", message)
	}
}

func TestRepairFixesWhatWasPastedAndSaysWhatItChangedOnStderr(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "{a: True, // why\n'b': [1,],}"
	if out := h.ok("json", "show", "--repair", "--compact"); out != "{\"a\":true,\"b\":[1]}\n" {
		t.Errorf("%q", out)
	}
	want := "stdin:1:2: quoted the key a\nstdin:1:5: True became true\nstdin:1:11: removed a comment\n" +
		"stdin:2:1: double-quoted a single-quoted string\nstdin:2:8: removed a trailing comma\n" +
		"stdin:2:10: removed a trailing comma\n"
	if got := h.err.String(); got != want {
		t.Errorf("%q", got)
	}
}

func TestADuplicateJSONKeyIsWarnedOfOnStderr(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = `{"a": 1, "a": 2}`
	if out := h.ok("json", "show", "--compact"); out != "{\"a\":2}\n" {
		t.Errorf("%q", out)
	}
	if got := h.err.String(); !strings.HasPrefix(got, `warning: stdin:1:10: the key "a" again`) {
		t.Errorf("%q", got)
	}
}

func TestExpandUnpacksJSONHeldInStrings(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = `{"properties": {"definition": "{\"actions\": {}}"}}`
	if out := h.ok("json", "show", "--expand", "--compact"); out != "{\"properties\":{\"definition\":{\"actions\":{}}}}\n" {
		t.Errorf("%q", out)
	}
	contains(t, h.err.String(), "expanded 1 string(s) holding JSON")
}

func TestNoJSONPipedOnATerminalExplainsHowToUseIt(t *testing.T) {
	h := newHarness(t, nil)
	message, hint := problem(h.fails(1, "json", "show"))
	if message != "no JSON to read" || !strings.Contains(hint, "| "+brand.Command+" json show") {
		t.Errorf("%q, %q", message, hint)
	}
}

func TestAJSONFileThatIsNotUTF8IsAnInputError(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "latin.json", "{\"a\": \"\xff\"}")
	want := "cannot read " + path + ": 'utf-8' codec can't decode byte 0xff in position 7: invalid start byte"
	if message, _ := problem(h.fails(1, "json", "show", path)); message != want {
		t.Errorf("%q", message)
	}
}

func TestYAMLReadsBackAsTheJSONItCameFrom(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = jsonDocument
	out := h.ok("json", "show", "--yaml")
	if strings.Contains(out, "\x1b[") {
		t.Errorf("coloured in a pipe: %q", out)
	}
	read, err := yamlreader.Parse(out)
	if err != nil || len(read.Documents) != 1 {
		t.Fatalf("%v: %q", err, out)
	}
	sameValue(t, jsontext.Write(read.Documents[0], jsontext.Options{}), jsonDocument)
}

func TestYAMLDocumentsFromJSONLinesAreSeparatedAndCanBeColoured(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "{\"b\":1,\"a\":2}\n{\"c\":3}\n"
	if out := h.ok("json", "show", "--yaml", "--sort-keys"); out != "a: 2\nb: 1\n---\nc: 3\n" {
		t.Errorf("%q", out)
	}
	h.stdin = jsonDocument
	coloured := h.ok("json", "show", "--yaml", "--colour")
	contains(t, coloured, "\x1b[")
	if plain := h.ok("json", "show", "--yaml"); colour.Strip(coloured) != plain {
		t.Errorf("%q is not %q in colour", coloured, plain)
	}
}

func TestYAMLHasNoCompactForm(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "{}"
	if message, _ := problem(h.fails(1, "json", "show", "--yaml", "--compact")); message != "--compact is for JSON; YAML has no one-line form here" {
		t.Errorf("%q", message)
	}
}

// get -----------------------------------------------------------------------------------

func TestGetWritesTextAsItIsSoAQueryPipesStraightOn(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "rule.json", jsonRule)
	if out := h.ok("json", "get", path, "query"); out != ruleQuery+"\n" {
		t.Errorf("%q", out)
	}
}

func TestGetWritesAnythingElseAsJSONPrettyAloneAndOnePerLineWhenMany(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = jsonRule
	if out := h.ok("json", "get", "-", "alert.mitre[0]"); out != "{\n  \"tactic\": \"CommandAndControl\"\n}\n" {
		t.Errorf("%q", out)
	}
	if out := h.ok("json", "get", "-", "alert.mitre[]"); out != "{\"tactic\": \"CommandAndControl\"}\n{\"tactic\": \"Execution\"}\n" {
		t.Errorf("%q", out)
	}
	if out := h.ok("json", "get", "-", "alert.mitre[].tactic"); out != "CommandAndControl\nExecution\n" {
		t.Errorf("%q", out)
	}
}

func TestGetReadsEachOfSeveralDocuments(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "{\"level\": \"warn\"}\n{\"other\": 1}\n{\"level\": \"error\"}\n"
	if out := h.ok("json", "get", "-", "level"); out != "warn\nerror\n" {
		t.Errorf("%q", out)
	}
}

func TestGetSaysWhatIsThereWhenNothingIs(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = jsonRule
	message, hint := problem(h.fails(1, "json", "get", "-", "qurey"))
	if message != "nothing at qurey" || !strings.Contains(hint, "display_name, query, alert") {
		t.Errorf("%q, %q", message, hint)
	}
}

func TestABadPathIsRefusedBeforeAnythingIsRead(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "not even json"
	if message, _ := problem(h.fails(1, "json", "get", "-", "a..b")); !strings.Contains(message, "field path") {
		t.Errorf("%q", message)
	}
}

func TestGetCanReachInsideJSONHeldInAString(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = `{"definition": "{\"actions\": {\"Compose\": {\"type\": \"Compose\"}}}"}`
	if message, _ := problem(h.fails(1, "json", "get", "-", "definition.actions")); message != "nothing at definition.actions" {
		t.Errorf("%q", message)
	}
	sameValue(t, h.ok("json", "get", "-", "definition.actions", "--expand"), `{"Compose": {"type": "Compose"}}`)
}

func TestGetFromAFolderIsATableOfEachFile(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	documentFile(t, folder, "identity/a.json", jsonRule)
	documentFile(t, folder, "endpoint/b.json", `{"alert": {"severity": "high"}}`)
	documentFile(t, folder, "endpoint/none.json", "{}")
	documentFile(t, folder, "notes.txt", "not json")
	lines := strings.Split(strings.TrimSuffix(h.ok("json", "get", folder, "alert.severity"), "\n"), "\n")
	want := [][]string{
		{"FILE", "PATH", "VALUE"},
		{filepath.Join(folder, "endpoint", "b.json"), "alert.severity", "high"},
		{filepath.Join(folder, "identity", "a.json"), "alert.severity", "medium"},
	}
	var rows [][]string
	for number, line := range lines {
		// The second line is the rule under the headers.
		if number != 1 {
			rows = append(rows, strings.Fields(line))
		}
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("%q", rows)
	}
	contains(t, h.err.String(), "nothing at alert.severity in 1 file(s): "+filepath.Join(folder, "endpoint", "none.json"))
}

func TestGetWithOutputGivesRecordsForScripts(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "rule.json", jsonRule)
	want := []map[string]any{{"file": path, "path": "alert.mitre[0]", "value": map[string]any{"tactic": "CommandAndControl"}}}
	if got := records(t, h.ok("json", "get", path, "alert.mitre[0]", "-o", "json")); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestGetFromAFolderWithNothingThereIsNotFound(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	documentFile(t, folder, "a.json", "{}")
	if message, _ := problem(h.fails(1, "json", "get", folder, "query")); message != "nothing at query in 1 file(s)" {
		t.Errorf("%q", message)
	}
}

func TestAFolderWithNoJSONIsAnInputError(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	documentFile(t, folder, "notes.txt", "hello")
	if message, _ := problem(h.fails(1, "json", "get", folder, "query")); message != "no .json files under "+folder {
		t.Errorf("%q", message)
	}
}

// check ---------------------------------------------------------------------------------

func TestCheckPassesCleanJSONAndSaysSo(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "ok.json", jsonDocument)
	h.ok("json", "check", path)
	contains(t, h.err.String(), "1 file(s): 0 error(s), 0 warning(s)")
}

func TestJSONCheckListsEachProblemWithItsPlaceAndExits3OnAnError(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	documentFile(t, folder, "ok.json", "{}")
	bad := documentFile(t, folder, "deep/bad.json", "{\n  // note\n  'a': 1\n}")
	stderr := h.fails(3, "json", "check", folder, "-o", "json")
	want := []map[string]any{
		{"file": bad, "line": 2.0, "column": 3.0, "severity": "error", "rule": "comment", "message": "a comment: JSON has none"},
		{"file": bad, "line": 3.0, "column": 3.0, "severity": "error", "rule": "single-quote",
			"message": "a single-quoted string: JSON strings take double quotes"},
	}
	if got := records(t, h.out.String()); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	contains(t, stderr, "2 file(s): 2 error(s), 0 warning(s)", "'"+brand.Command+" json show --repair' fixes 2 of the errors")
}

func TestJSONWarningsAlonePassUnlessStrict(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = `{"a": 1, "A": 2}`
	contains(t, h.ok("json", "check", "-"), "case-only-key", "stdin")
	h.fails(3, "json", "check", "-", "--strict")
}

func TestCheckSeesAByteOrderMarkThatShowReadsPast(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "bom.json", "\xef\xbb\xbf{\"a\": 1}")
	if out := h.ok("json", "show", path, "--compact"); out != "{\"a\":1}\n" {
		t.Errorf("%q", out)
	}
	contains(t, h.ok("json", "check", path), "byte-order-mark")
}

// noteRows is each record of a check's -o json as the file's name, line, column, rule
// and message.
func noteRows(t *testing.T, stdout string) []string {
	t.Helper()
	var rows []string
	for _, row := range records(t, stdout) {
		rows = append(rows, fmt.Sprintf("%s %v %v %s %s", filepath.Base(row["file"].(string)), row["line"], row["column"],
			row["rule"], row["message"]))
	}
	return rows
}

func TestJSONCheckWithASchemaPlacesWhatEachFileBreaksOfIt(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	schema := documentFile(t, folder, "rule.schema.json",
		`{"type": "object", "additionalProperties": false, "properties": {"status": {"enum": ["enabled", "disabled"]}}}`)
	documentFile(t, folder, "rules/a.json", "{\n  \"status\": \"Enabled\",\n  \"statuss\": 1\n}\n")
	documentFile(t, folder, "rules/b.json", `{"status": "enabled",}`)
	h.fails(3, "json", "check", filepath.Join(folder, "rules"), "--schema", schema, "-o", "json")
	want := []string{
		"a.json 2 13 schema-enum status: Enabled is not one of enabled or disabled: did you mean enabled?",
		"a.json 3 3 schema-unknown-key statuss: not a key here: did you mean status?",
		"b.json 1 21 trailing-comma a trailing comma",
	}
	if got := noteRows(t, h.out.String()); !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

func TestCheckWithSchemaWDLChecksABareLogicAppDefinition(t *testing.T) {
	if _, err := wdlSchema(); err != nil {
		t.Skipf("Logic Apps' own schema is not ported yet: %v", err)
	}
	h := newHarness(t, nil)
	text := `{"$schema": "https://schema.management.azure.com/providers/Microsoft.Logic/schemas/2016-06-01/workflowdefinition.json#", ` +
		"\"contentVersion\": \"1.0.0.0\",\n  \"actions\": {\"Call\": {\"type\": \"Htpp\"}}\n}\n"
	definition := documentFile(t, t.TempDir(), "router.json", text)
	h.fails(3, "json", "check", definition, "--schema", "wdl", "-o", "json")
	found := records(t, h.out.String())
	if len(found) != 1 {
		t.Fatalf("%v", found)
	}
	row := found[0]
	message, _ := row["message"].(string)
	if row["line"] != 2.0 || row["column"] != 32.0 || row["rule"] != "schema-one-of" ||
		!strings.HasPrefix(message, "actions.Call.type: Htpp is not one of ApiConnection, ") ||
		!strings.HasSuffix(message, " Xslt or JavaScriptCode: did you mean Http?") {
		t.Errorf("%v", row)
	}
}

// Until Logic Apps' schema is ported, --schema wdl says so, and reads nothing as a file
// called wdl.
func TestSchemaWDLSaysSoWhileItIsNotInTheBuild(t *testing.T) {
	if _, err := wdlSchema(); err == nil {
		t.Skip("Logic Apps' own schema is in this build")
	}
	h := newHarness(t, nil)
	t.Chdir(t.TempDir())
	documentFile(t, ".", "wdl", `{"type": "array"}`)
	for _, group := range []string{"json", "yaml"} {
		h.stdin = "{}"
		message, hint := problem(h.fails(1, group, "check", "-", "--schema", "wdl"))
		if message != "--schema wdl is not in this build yet" || hint == "" {
			t.Errorf("%s: %q, %q", group, message, hint)
		}
	}
}

func TestASchemaFileNamedWDLIsNamedAsAPath(t *testing.T) {
	h := newHarness(t, nil)
	t.Chdir(t.TempDir())
	documentFile(t, ".", "wdl", `{"type": "array"}`)
	h.stdin = "{}"
	h.fails(3, "json", "check", "-", "--schema", "./wdl")
	contains(t, h.out.String(), "the document: should be a list, but is a map")
}

func TestJSONCheckRefusesASchemaItCannotUse(t *testing.T) {
	h := newHarness(t, nil)
	schema := documentFile(t, t.TempDir(), "rule.schema.json", `{"prefixItems": [true]}`)
	h.stdin = "[]"
	want := "cannot use the schema " + schema + ": prefixItems, which this does not check (#/prefixItems)"
	if message, _ := problem(h.fails(1, "json", "check", "-", "--schema", schema)); message != want {
		t.Errorf("%q", message)
	}
}

// merge ---------------------------------------------------------------------------------

// mergeFiles writes the base and each overlay to folder, as base.json, over1.json and so
// on, and is the command line that merges them.
func mergeFiles(t *testing.T, folder string, overlays ...string) []string {
	t.Helper()
	line := []string{"json", "merge", documentFile(t, folder, "base.json", mergeBase)}
	for number, overlay := range overlays {
		line = append(line, documentFile(t, folder, fmt.Sprintf("over%d.json", number+1), overlay))
	}
	return line
}

func TestMergeLaysEachFileOverTheLastAndWritesTheResult(t *testing.T) {
	h := newHarness(t, nil)
	out := h.ok(mergeFiles(t, t.TempDir(), `{"rule": {"frequency": "PT0S"}}`, `{"rule": {"severity": "high"}}`)...)
	sameValue(t, out, `{"rule": {"frequency": "PT0S", "severity": "high"}, "actions": [{"name": "a", "v": 1}]}`)
	if !strings.HasPrefix(out, "{\n  \"rule\": {\n    \"frequency\"") {
		t.Errorf("%q", out)
	}
}

func TestMergeWritesAsShowDoes(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	out := h.ok(append(mergeFiles(t, folder, `{"b": 1}`), "--compact", "--sort-keys")...)
	if out != "{\"actions\":[{\"name\":\"a\",\"v\":1}],\"b\":1,\"rule\":{\"frequency\":\"PT1H\",\"severity\":\"medium\"}}\n" {
		t.Errorf("%q", out)
	}
	// 12:30 is quoted, so a YAML 1.1 reader takes it for text too.
	contains(t, h.ok(append(mergeFiles(t, folder, `{"b": "12:30"}`), "--yaml")...), "\nb: \"12:30\"\n")
}

func TestMergeAsAPatchDeletesWhatIsNull(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	overlay := `{"rule": {"severity": null}, "actions": null}`
	sameValue(t, h.ok(append(mergeFiles(t, folder, overlay), "--patch")...), `{"rule": {"frequency": "PT1H"}}`)
	deep := h.ok(mergeFiles(t, folder, `{"rule": {"severity": null}}`)...)
	sameValue(t, deep, `{"rule": {"frequency": "PT1H", "severity": null}, "actions": [{"name": "a", "v": 1}]}`)
}

func TestMergeListsByKey(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	overlay := `{"actions": [{"name": "a", "v": 2}, {"name": "b", "v": 3}]}`
	want := `{"rule": {"frequency": "PT1H", "severity": "medium"}, "actions": [{"name": "a", "v": 2}, {"name": "b", "v": 3}]}`
	sameValue(t, h.ok(append(mergeFiles(t, folder, overlay), "--lists", "by-key=name")...), want)
	sameValue(t, h.ok(mergeFiles(t, folder, overlay)...), want)
}

func TestMergeRefusesAListModeItHasNotGot(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	if _, hint := problem(h.fails(1, append(mergeFiles(t, folder, "{}"), "--lists", "sideways")...)); !strings.Contains(hint, "by-key=FIELD") {
		t.Errorf("%q", hint)
	}
	message, _ := problem(h.fails(1, append(mergeFiles(t, folder, "{}"), "--lists", "append", "--patch")...))
	if !strings.Contains(message, "always replaces lists") {
		t.Errorf("%q", message)
	}
}

func TestMergeStrictNamesEachUnknownKeyAndItsFileAndExits3(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	line := append(mergeFiles(t, folder, `{"rule": {"frequncy": "PT0S"}}`, `{"owner": null}`), "--strict", "--patch")
	stderr := h.fails(3, line...)
	if h.out.Len() != 0 {
		t.Errorf("stdout: %q", h.out)
	}
	contains(t, stderr,
		"error: "+filepath.Join(folder, "over1.json")+": adds rule.frequncy, which nothing before had",
		"error: "+filepath.Join(folder, "over2.json")+": deletes owner, which is not there", "spelling")
	h.ok(append(mergeFiles(t, t.TempDir(), `{"rule": {"frequency": "PT0S"}}`), "--strict")...)
}

func TestMergeChangesSayWhatEachFileDid(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	line := append(mergeFiles(t, folder, `{"rule": {"frequency": "PT0S"}, "owner": "secops"}`, `{"rule": {"severity": null}}`),
		"--patch", "--changes", "-o", "json")
	over1, over2 := filepath.Join(folder, "over1.json"), filepath.Join(folder, "over2.json")
	want := []map[string]any{
		{"path": "rule.frequency", "change": "changed", "from": "PT1H", "to": "PT0S", "file": over1},
		{"path": "owner", "change": "added", "from": nil, "to": "secops", "file": over1},
		{"path": "rule.severity", "change": "removed", "from": "medium", "to": nil, "file": over2},
	}
	if got := records(t, h.ok(line...)); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	contains(t, h.err.String(), "1 added, 1 changed, 1 removed")
}

func TestMergeChangesAsATableShowADashForWhatWasNotThere(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	out := h.ok(append(mergeFiles(t, folder, `{"owner": "secops", "rule": {"severity": "high"}}`), "--changes")...)
	lines := strings.Split(out, "\n")
	over1 := filepath.Join(folder, "over1.json")
	for number, want := range map[int][]string{
		0: {"PATH", "CHANGE", "FROM", "TO", "FILE"},
		2: {"owner", "added", "-", "secops", over1},
		3: {"rule.severity", "changed", "medium", "high", over1},
	} {
		if got := strings.Fields(lines[number]); !reflect.DeepEqual(got, want) {
			t.Errorf("line %d: %q", number, got)
		}
	}
}

func TestMergeOutputNeedsChanges(t *testing.T) {
	h := newHarness(t, nil)
	message, hint := problem(h.fails(1, append(mergeFiles(t, t.TempDir(), "{}"), "-o", "json")...))
	if message != "-o shapes the changes, so it needs --changes" || hint != "the merged document is JSON, or YAML with --yaml" {
		t.Errorf("%q, %q", message, hint)
	}
}

func TestMergeNamesEachDocumentOfAFileHoldingSeveral(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "{\"a\": 1}\n{\"a\": 2}\n"
	var files []any
	for _, record := range records(t, h.ok(append(mergeFiles(t, t.TempDir()), "-", "--changes", "-o", "json")...)) {
		files = append(files, record["file"])
	}
	if !reflect.DeepEqual(files, []any{"stdin (document 1)", "stdin (document 2)"}) {
		t.Errorf("%v", files)
	}
}

func TestMergeReadsStdinOnceAndNoFolders(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "{}"
	if message, _ := problem(h.fails(1, "json", "merge", "-", "-")); message != "stdin can be read only once" {
		t.Errorf("%q", message)
	}
	folder := t.TempDir()
	message, hint := problem(h.fails(1, "json", "merge", folder))
	if message != folder+" is a folder: merge takes files, in the order they apply" || !strings.Contains(hint, "overlays/*.json") {
		t.Errorf("%q, %q", message, hint)
	}
}

func TestMergeRepairsAndExpandsEachFileAsAsked(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	base := documentFile(t, folder, "base.json", "{'a': 1, // note\n}")
	held := documentFile(t, folder, "held.json", `{"d": "{\"x\": 1}"}`)
	if _, hint := problem(h.fails(1, "json", "merge", base, held)); !strings.Contains(hint, "--repair fixes") {
		t.Errorf("%q", hint)
	}
	if out := h.ok("json", "merge", base, held, "--repair", "--expand", "-c"); out != "{\"a\":1,\"d\":{\"x\":1}}\n" {
		t.Errorf("%q", out)
	}
	contains(t, h.err.String(), base+":1:2: double-quoted a single-quoted string")
}

// The command line -----------------------------------------------------------------------
//
// What the Python does with each of these was looked at, and is the same here: its groups
// show their help and exit 2 when no command is named, and the json of old, which took
// the file itself, is a usage error now.

func TestJSONAndYAMLWithNoCommandShowHelpAndExit2(t *testing.T) {
	h := newHarness(t, nil)
	for group, commands := range map[string][]string{"json": {"show", "get", "check", "merge"}, "yaml": {"show", "get", "check"}} {
		if stderr := h.fails(2, group); stderr != "" {
			t.Errorf("%s: stderr %q", group, stderr)
		}
		contains(t, h.out.String(), append(commands, brand.Command+" "+group)...)
		// Asked for, the help is not a mistake.
		h.ok(group, "--help")
	}
}

func TestTheJSONCommandOfOldIsAUsageError(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "in.json", "[1]")
	h.stdin = "[1]"
	for _, line := range [][]string{{"json", path}, {"json", "--yaml"}, {"json", "--compact"}, {"yaml", path}, {"yaml", "--json"}} {
		if stderr := h.fails(2, line...); !strings.Contains(stderr, "unknown") || h.out.Len() != 0 {
			t.Errorf("%v: %q, and stdout %q", line, stderr, h.out)
		}
	}
}

func TestJSONOptionsOutOfRangeAreUsageErrors(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "[1]"
	for _, line := range [][]string{
		{"json", "show", "--indent", "9"}, {"json", "show", "--indent", "-1"}, {"json", "merge", "-", "--indent", "9"},
		{"yaml", "show", "--indent", "9"}, {"json", "get", "-", ".", "-o", "xml"}, {"json", "get", "-", ".", "-o", "JSON"},
		{"json", "check", "-", "-o", "Table"}, {"json", "get", "-", ".", "--sort", ":desc"}, {"json", "check", "-", "-p", "dev"},
		{"json", "show", "a.json", "b.json"}, {"json", "get", "-"}, {"json", "check"}, {"json", "merge"}, {"yaml", "check"},
		{"yaml", "show", "--repair"}, {"yaml", "get", "-", ".", "--expand"},
	} {
		h.fails(2, line...)
		if h.out.Len() != 0 {
			t.Errorf("%v: stdout %q", line, h.out)
		}
	}
	if out := h.ok("json", "show", "--indent", "0", "--indent", "8", "-c"); out != "[1]\n" {
		t.Errorf("%q", out)
	}
}

func TestAnOutputShapeIsNotNeededUntilItIsGiven(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = `{"a": [1, 2.0, "x"]}`
	if out := h.ok("json", "get", "-", "a[]"); out != "1\n2.0\nx\n" {
		t.Errorf("%q", out)
	}
	if out := h.ok("json", "get", "-", "a[]", "-o", "csv"); out != "FILE,PATH,VALUE\nstdin,a[0],1\nstdin,a[1],2.0\nstdin,a[2],x\n" {
		t.Errorf("%q", out)
	}
	if out := h.ok("json", "get", "-", "a[]", "-o", "tsv", "--sort", "VALUE:desc"); out != "stdin\ta[2]\tx\nstdin\ta[1]\t2.0\nstdin\ta[0]\t1\n" {
		t.Errorf("%q", out)
	}
	// A value keeps the form its document gave it: 2.0 is not 2, and keys keep their order.
	h.stdin = `{"a": {"z": 2.0, "b": 1e3}}`
	want := "[\n  {\n    \"file\": \"stdin\",\n    \"path\": \"a\",\n    \"value\": {\n      \"z\": 2.0,\n      \"b\": 1000.0\n    }\n  }\n]\n"
	if out := h.ok("json", "get", "-", "a", "-o", "json"); out != want {
		t.Errorf("%q", out)
	}
}

// The Python writes through click, which takes colour codes out of everything written
// where colour is off: a value holding codes of its own comes out clean in a pipe.
func TestColourCodesInAValueAreDroppedWhereColourIsOff(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = `{"a": "\u001b[31mred\u001b[0m", "k\u001b[2m": 1}`
	if out := h.ok("json", "get", "-", "a"); out != "red\n" {
		t.Errorf("%q", out)
	}
	if out := h.ok("json", "show", "-c"); out != "{\"a\":\"\\u001b[31mred\\u001b[0m\",\"k\\u001b[2m\":1}\n" {
		t.Errorf("%q", out)
	}
	if out := h.ok("json", "show", "--yaml"); out != "a: \"\\u001b[31mred\\u001b[0m\"\n\"k\\u001b[2m\": 1\n" {
		t.Errorf("%q", out)
	}
	message, hint := problem(h.fails(1, "json", "get", "-", "nope"))
	if message != "nothing at nope" || hint != `the document is an object with: a, ["k"]` {
		t.Errorf("%q, %q", message, hint)
	}
	// In colour, what a value holds is written as it is.
	if out := h.ok("--colour", "json", "get", "-", "a"); out != "\x1b[31mred\x1b[0m\n" {
		t.Errorf("%q", out)
	}
}

// --colour before the command's name is the root's, and colours the warnings too; after
// it, it is the command's own, and colours the document alone.
func TestColourBeforeTheCommandIsTheRootsAndAfterItTheCommandsOwn(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = `{"a": 1, "a": 2}`
	painted := "\x1b[38;5;196m\x1b[1m{\x1b[0m"
	cases := []struct {
		line            []string
		warning, object bool
	}{
		{[]string{"json", "show", "-c"}, false, false},
		{[]string{"json", "show", "-c", "--colour"}, false, true},
		{[]string{"--colour", "json", "show", "-c"}, true, true},
		{[]string{"--colour", "json", "show", "-c", "--no-colour"}, true, false},
		{[]string{"--no-colour", "json", "show", "-c", "--colour"}, false, true},
		{[]string{"-v", "--log-level", "warn", "--colour", "json", "show", "-c"}, true, true},
		{[]string{"--colour", "--no-colour", "json", "merge", "-", "-c"}, false, false},
		{[]string{"--colour", "json", "merge", "-", "-c"}, true, true},
		{[]string{"json", "merge", "-", "-c", "--colour"}, false, true},
	}
	for _, c := range cases {
		out := h.ok(c.line...)
		if got := strings.HasPrefix(out, painted); got != c.object {
			t.Errorf("%v: the document is %q", c.line, out)
		}
		if got := strings.HasPrefix(h.err.String(), "\x1b[33mwarning: "); got != c.warning {
			t.Errorf("%v: the warning is %q", c.line, h.err)
		}
	}
}

func TestAFileThatMayNotBeReadIsAUsageError(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	path := documentFile(t, folder, "locked.json", "{}")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if file, err := os.Open(path); err == nil {
		_ = file.Close()
		t.Skip("this user can read anything")
	}
	want := "path '" + path + "' is not readable."
	for _, line := range [][]string{{"json", "show", path}, {"json", "get", path, "."}, {"json", "check", path},
		{"json", "merge", path}, {"yaml", "show", path}, {"yaml", "get", path, "."}, {"yaml", "check", path}} {
		contains(t, usageError(h.fails(2, line...)), want)
	}
	// --schema is not a path to the command line, so its file is the command's to report.
	h.stdin = "{}"
	message, _ := problem(h.fails(1, "json", "check", "-", "--schema", path))
	if message != "cannot read "+path+": [Errno 13] Permission denied: '"+path+"'" {
		t.Errorf("%q", message)
	}
}

func TestAPathIsNamedAsThePythonNamesIt(t *testing.T) {
	h := newHarness(t, nil)
	t.Chdir(t.TempDir())
	documentFile(t, ".", "rules/a.json", "{'a': 1}")
	documentFile(t, ".", "rules/b.json", `{"a": 2}`)
	// The path as pathlib writes it where the test runs: rules\a.json on Windows.
	a, b := filepath.FromSlash("rules/a.json"), filepath.FromSlash("rules/b.json")
	for _, given := range []string{"rules/a.json", "./rules//a.json", "rules/./a.json"} {
		if message, _ := problem(h.fails(1, "json", "show", given)); !strings.HasPrefix(message, a+": not JSON") {
			t.Errorf("%s: %q", given, message)
		}
	}
	if out := h.ok("json", "get", "./rules/", "a", "--repair", "-o", "tsv"); out != a+"\ta\t1\n"+b+"\ta\t2\n" {
		t.Errorf("%q", out)
	}
	if message, _ := problem(h.fails(1, "json", "merge", "rules/")); !strings.HasPrefix(message, "rules is a folder") {
		t.Errorf("%q", message)
	}
	if runtime.GOOS == "windows" {
		// Windows words these two failures its own way (docs/differences.md).
		return
	}
	if message, _ := problem(h.fails(1, "json", "show", "rules")); message != "cannot read rules: [Errno 21] Is a directory: 'rules'" {
		t.Errorf("%q", message)
	}
	if message, _ := problem(h.fails(1, "json", "show", "rules/b.json/x")); message != "cannot read rules/b.json/x: [Errno 20] Not a directory: 'rules/b.json/x'" {
		t.Errorf("%q", message)
	}
}
