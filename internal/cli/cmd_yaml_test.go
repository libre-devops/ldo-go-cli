package cli

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

// The twin of the Python ldo's tests/cli/commands/test_yaml_files.py, test for test.

const (
	yamlPipeline = "# Shared by every job.\ndefaults: &defaults\n  image: alpine:3\n  retry: 2\njobs:\n  - name: build\n" +
		"    <<: *defaults\n    on: yes\n  - name: test\n    <<: *defaults\n    retry: 0\n    at: 12:30\n"
	// yamlExpanded is what a reader gets from the pipeline, as JSON.
	yamlExpanded = `{"defaults": {"image": "alpine:3", "retry": 2}, "jobs": [` +
		`{"name": "build", "image": "alpine:3", "retry": 2, "on": "yes"}, ` +
		`{"name": "test", "image": "alpine:3", "retry": 0, "at": "12:30"}]}`
	yamlRuleSchema = `{"type": "object", "additionalProperties": false, "required": ["status"], "properties": {` +
		`"status": {"enum": ["enabled", "disabled"]}, "owner": {"deprecated": true, "description": "Use owners."}}}`
)

// show ----------------------------------------------------------------------------------

func TestYAMLIsShownAsAReaderGetsItPlainWhenPiped(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = yamlPipeline
	out := h.ok("yaml", "show")
	// Comments are not data, and merges are filled in.
	for _, unwanted := range []string{"\x1b[", "#", "<<"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q in %q", unwanted, out)
		}
	}
	read, err := yamlreader.Parse(out)
	if err != nil || len(read.Documents) != 1 {
		t.Fatalf("%v: %q", err, out)
	}
	sameValue(t, jsontext.Write(read.Documents[0], jsontext.Options{}), yamlExpanded)
}

func TestValuesYAML11ReadsDifferentlyAreQuoted(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: yes\nb: 12:30\nc: 010\n"
	if out := h.ok("yaml", "show"); out != "a: \"yes\"\nb: \"12:30\"\nc: 10\n" {
		t.Errorf("%q", out)
	}
}

func TestJSONComesOutTypedAsYAML12TypesIt(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = yamlPipeline
	out := h.ok("yaml", "show", "--json")
	sameValue(t, out, yamlExpanded)
	if !strings.HasPrefix(out, "{\n  \"defaults\"") {
		t.Errorf("%q", out)
	}
}

func TestCompactJSONIsALinePerDocument(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: 1\n---\n- b\n"
	if out := h.ok("yaml", "show", "--json", "-c"); out != "{\"a\":1}\n[\"b\"]\n" {
		t.Errorf("%q", out)
	}
}

func TestCompactNeedsJSON(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: 1\n"
	if message, _ := problem(h.fails(1, "yaml", "show", "--compact")); message != "--compact is for JSON: give --json with it" {
		t.Errorf("%q", message)
	}
}

func TestYAMLDocumentsAreKeptApartAndKeysCanBeSorted(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "b: 1\na: 2\n---\nc: 3\n"
	if out := h.ok("yaml", "show", "--sort-keys"); out != "a: 2\nb: 1\n---\nc: 3\n" {
		t.Errorf("%q", out)
	}
}

func TestYAMLColourCanBeForcedAndChangesNothingButColour(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "pipeline.yml", yamlPipeline)
	plain := h.ok("yaml", "show", path, "--indent", "4")
	coloured := h.ok("yaml", "show", path, "--indent", "4", "--colour")
	contains(t, coloured, "\x1b[")
	if colour.Strip(coloured) != plain {
		t.Errorf("%q is not %q in colour", coloured, plain)
	}
	contains(t, plain, "\n    image: ")
}

func TestInfinityIsShownAsYAMLButRefusedAsJSON(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: .inf\n"
	if out := h.ok("yaml", "show"); out != "a: .inf\n" {
		t.Errorf("%q", out)
	}
	h.stdin = "a: [1, -.inf]\n"
	message, hint := problem(h.fails(1, "yaml", "show", "--json"))
	if message != "stdin: -.inf at a[1], and JSON has no infinity or NaN" || hint != "leave out --json to see it as YAML" {
		t.Errorf("%q, %q", message, hint)
	}
}

func TestAYAMLErrorNamesTheFileLineAndColumn(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "gitlab-ci.yml", "build:\n  script:\n    - !reference [.a, b]\n")
	message, hint := problem(h.fails(1, "yaml", "show", path))
	if !strings.HasPrefix(message, path+": the tag !reference at line 3, column 7") || !strings.Contains(hint, "GitLab's !reference") {
		t.Errorf("%q, %q", message, hint)
	}
}

func TestAYAMLKeyGivenTwiceIsAWarningWithItsPlace(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "twice.yaml", "a: 1\nb: 2\na: 3\n")
	if out := h.ok("yaml", "show", path); out != "a: 3\nb: 2\n" {
		t.Errorf("%q", out)
	}
	contains(t, h.err.String(), path+`:3:1: the key "a" again (first at line 1, column 1)`)
}

func TestAnEmptyYAMLInputIsRefused(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "# nothing but this\n"
	if message, _ := problem(h.fails(1, "yaml", "show")); message != "the input holds no document, only comments" {
		t.Errorf("%q", message)
	}
}

func TestNoYAMLPipedOnATerminalExplainsHowToUseIt(t *testing.T) {
	h := newHarness(t, nil)
	message, hint := problem(h.fails(1, "yaml", "show"))
	if message != "no YAML to read" || !strings.Contains(hint, "yaml show pipeline.yml") {
		t.Errorf("%q, %q", message, hint)
	}
}

// get -----------------------------------------------------------------------------------

func TestYAMLTextComesOutAsItIsAndTheRestAsJSON(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "pipeline.yml", yamlPipeline)
	if out := h.ok("yaml", "get", path, "jobs[].name"); out != "build\ntest\n" {
		t.Errorf("%q", out)
	}
	sameValue(t, h.ok("yaml", "get", path, "jobs[-1]"), `{"name": "test", "image": "alpine:3", "retry": 0, "at": "12:30"}`)
	if out := h.ok("yaml", "get", path, "jobs[].retry"); out != "2\n0\n" {
		t.Errorf("%q", out)
	}
}

func TestEachYAMLDocumentIsLookedIn(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "kind: Service\n---\n- a\n"
	if out := h.ok("yaml", "get", "-", "kind"); out != "Service\n" {
		t.Errorf("%q", out)
	}
}

func TestNothingThereInYAMLIsNotFound(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "pipeline.yml", yamlPipeline)
	if message, _ := problem(h.fails(1, "yaml", "get", path, "jobs[0].stage")); message != "nothing at jobs[0].stage" {
		t.Errorf("%q", message)
	}
}

func TestALoneInfinityIsWrittenAsYAMLAndANestedOneRefused(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: .nan\nb: [.inf]\n"
	if out := h.ok("yaml", "get", "-", "a"); out != ".nan\n" {
		t.Errorf("%q", out)
	}
	if message, _ := problem(h.fails(1, "yaml", "get", "-", "b")); message != "stdin: .inf at b[0], and JSON has no infinity or NaN" {
		t.Errorf("%q", message)
	}
}

func TestAFolderIsATableOfEveryYAMLAndYMLFile(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	documentFile(t, folder, "a.yml", "on: push\n")
	documentFile(t, folder, "nested/b.yaml", "on: [pull_request]\n")
	documentFile(t, folder, "nested/c.yaml", "name: no trigger\n")
	documentFile(t, folder, "notes.txt", "on: ignored\n")
	want := []map[string]any{
		{"file": filepath.Join(folder, "a.yml"), "path": "on", "value": "push"},
		{"file": filepath.Join(folder, "nested", "b.yaml"), "path": "on", "value": []any{"pull_request"}},
	}
	if got := records(t, h.ok("yaml", "get", folder, "on", "-o", "json")); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	contains(t, h.err.String(), "nothing at on in 1 file(s): "+filepath.Join(folder, "nested", "c.yaml"))
}

func TestAFolderWithNoYAMLSaysSo(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	documentFile(t, folder, "a.json", "{}")
	if message, _ := problem(h.fails(1, "yaml", "get", folder, ".")); message != "no .yaml or .yml files under "+folder {
		t.Errorf("%q", message)
	}
}

func TestATableWritesInfinityAsYAMLButJSONRefusesIt(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: -.inf\n"
	if out := h.ok("yaml", "get", "-", "a", "-o", "csv"); out != "FILE,PATH,VALUE\nstdin,a,-.inf\n" {
		t.Errorf("%q", out)
	}
	if message, _ := problem(h.fails(1, "yaml", "get", "-", "a", "-o", "json")); message != "stdin: -.inf at a, and JSON has no infinity or NaN" {
		t.Errorf("%q", message)
	}
}

func TestAPathThatCannotBeReadSaysWhere(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: 1\n"
	if message, _ := problem(h.fails(1, "yaml", "get", "-", "a[")); message != "cannot read the field path 'a[' at character 2" {
		t.Errorf("%q", message)
	}
}

// check ---------------------------------------------------------------------------------

func TestYAMLCheckListsEachProblemWithItsPlaceAndExits3OnAnError(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	documentFile(t, folder, "rules/legacy.yaml", "status: on\nreview_by: 2027-01-31\n")
	broken := documentFile(t, folder, "rules/broken.yml", "display_name: [unclosed\n")
	documentFile(t, folder, "rules/clean.yaml", "status: enabled\n")
	stderr := h.fails(3, "yaml", "check", filepath.Join(folder, "rules"), "-o", "json")
	rows := records(t, h.out.String())
	var places []string
	for _, row := range rows {
		places = append(places, fmt.Sprintf("%s %v %s", filepath.Base(row["file"].(string)), row["line"], row["rule"]))
	}
	if want := []string{"broken.yml 1 not-yaml", "legacy.yaml 1 boolean-word", "legacy.yaml 2 date"}; !reflect.DeepEqual(places, want) {
		t.Fatalf("%q", places)
	}
	first := map[string]any{"file": broken, "line": 1.0, "column": 15.0, "severity": "error", "rule": "not-yaml",
		"message": "not YAML: the [ never closed by ]"}
	if !reflect.DeepEqual(rows[0], first) {
		t.Errorf("%v", rows[0])
	}
	contains(t, rows[2]["message"].(string), "2027-01-31T00:00:00Z")
	contains(t, stderr, "3 file(s): 1 error(s), 2 warning(s)")
}

func TestYAMLCheckPassesWarningsUnlessStrict(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "on: push\n"
	contains(t, h.ok("yaml", "check", "-"), "boolean-word")
	h.fails(3, "yaml", "check", "-", "--strict")
}

func TestCheckOfCleanYAMLSaysSo(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: 'yes'\nb: [1, 2]\n"
	h.ok("yaml", "check", "-")
	contains(t, h.err.String(), "1 file(s): 0 error(s), 0 warning(s)")
}

func TestYAMLCheckWithASchemaPlacesWhatEachFileBreaksOfIt(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	schema := documentFile(t, folder, "rule.schema.json", yamlRuleSchema)
	documentFile(t, folder, "rules/a.yaml", "statuss: enabled\n")
	documentFile(t, folder, "rules/b.yaml", "status: Enabled\n")
	documentFile(t, folder, "rules/c.yaml", "status: [unclosed\n")
	h.fails(3, "yaml", "check", filepath.Join(folder, "rules"), "--schema", schema, "-o", "json")
	want := []string{
		"a.yaml 1 1 schema-required the document: has no status, which it needs",
		"a.yaml 1 1 schema-unknown-key statuss: not a key here: did you mean status?",
		"b.yaml 1 9 schema-enum status: Enabled is not one of enabled or disabled: did you mean enabled?",
		"c.yaml 1 9 not-yaml not YAML: the [ never closed by ]",
	}
	if got := noteRows(t, h.out.String()); !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

func TestYAMLCheckWithASchemaPassesADeprecatedKeyUnlessStrict(t *testing.T) {
	h := newHarness(t, nil)
	schema := documentFile(t, t.TempDir(), "rule.schema.json", yamlRuleSchema)
	h.stdin = "status: enabled\nowner: soc\n"
	contains(t, h.ok("yaml", "check", "-", "--schema", schema), "owner: is deprecated (Use owners)")
	h.fails(3, "yaml", "check", "-", "--schema", schema, "--strict")
}

func TestYAMLCheckRefusesASchemaItCannotUseBeforeReadingAnyYAML(t *testing.T) {
	h := newHarness(t, nil)
	folder := t.TempDir()
	schema := documentFile(t, folder, "rule.schema.json", `{"$ref": "https://example.org/rule.json"}`)
	message, hint := problem(h.fails(1, "yaml", "check", filepath.Join(folder, "nowhere.yaml"), "--schema", schema))
	if !strings.HasPrefix(message, "cannot use the schema "+schema+": the reference https://") ||
		hint != "copy what it names into this schema's $defs, and refer to it there" {
		t.Errorf("%q, %q", message, hint)
	}
}

func TestYAMLCheckRefusesASchemaThatIsNotJSON(t *testing.T) {
	h := newHarness(t, nil)
	schema := documentFile(t, t.TempDir(), "rule.schema.json", "type: object\n")
	h.stdin = "a: 1\n"
	if message, _ := problem(h.fails(1, "yaml", "check", "-", "--schema", schema)); !strings.HasPrefix(message, "cannot read the schema "+schema+": not JSON") {
		t.Errorf("%q", message)
	}
}

// What stdin ends with is kept: a block that keeps its last line breaks has them counted.
func TestYAMLFromStdinIsReadAsItCame(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "text: |+\n  kept\n\n\n"
	if out := h.ok("yaml", "show", "--json", "-c"); out != "{\"text\":\"kept\\n\\n\\n\"}\n" {
		t.Errorf("%q", out)
	}
}
