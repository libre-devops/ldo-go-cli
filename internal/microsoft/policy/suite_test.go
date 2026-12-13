package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const suiteTests = `parameters:
  effect: Deny
cases:
  - name: Public blobs
    resource: RESOURCE_OPEN
    expect: Deny
  - name: Private blobs
    resource: RESOURCE_CLOSED
    expect: compliant
  - name: Audited, when asked
    resource: RESOURCE_OPEN
    parameters: {effect: Audit}
    expect: audit
`

// layout is a definitions folder with the definition name in it and a tests folder with
// tests for no-public-blobs.
func layout(t *testing.T, tests, name string) (string, string) {
	t.Helper()
	base := t.TempDir()
	definitions := filepath.Join(base, "definitions", "storage")
	folder := filepath.Join(base, "tests", "storage")
	for _, made := range []string{definitions, folder} {
		if err := os.MkdirAll(made, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	text := `{"properties": {"mode": "All", "parameters": {"effect": ` + effectParam + `}, "policyRule": ` +
		rule(`{"field": "`+publicBlobs+`", "equals": true}`, "[parameters('effect')]", "") + `}}`
	if err := os.WriteFile(filepath.Join(definitions, name+".json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	tests = strings.ReplaceAll(tests, "RESOURCE_OPEN", compactJSON(storage(t, `{"allowBlobPublicAccess": true}`)))
	tests = strings.ReplaceAll(tests, "RESOURCE_CLOSED", compactJSON(storage(t, `{"allowBlobPublicAccess": false}`)))
	if err := os.WriteFile(filepath.Join(folder, "no-public-blobs.yaml"), []byte(tests), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(base, "definitions"), filepath.Join(base, "tests")
}

func results(t *testing.T, tests, only, name string) []CaseResult {
	t.Helper()
	definitions, folder := layout(t, tests, name)
	found, err := FindDefinitions([]string{definitions})
	if err != nil {
		t.Fatal(err)
	}
	suite, err := LoadSuite(found, folder)
	if err != nil {
		t.Fatal(err)
	}
	return RunSuite(suite, sharedCatalogue(t), testNow, only)
}

func TestEveryCasePassesWithItsExpectedOutcome(t *testing.T) {
	found := results(t, suiteTests, "", "no-public-blobs")
	shown := []string{}
	for _, item := range found {
		if !item.Passed {
			t.Errorf("%s: %s", item.Case, item.Detail)
		}
		shown = append(shown, item.Case+"="+item.Outcome)
	}
	if strings.Join(shown, "|") != "Public blobs=Deny|Private blobs=compliant|Audited, when asked=Audit" {
		t.Errorf("%v", shown)
	}
	if !strings.HasSuffix(found[0].Where, "no-public-blobs.yaml:4:5") {
		t.Errorf("where: %s", found[0].Where)
	}
}

func TestOnlyRunsTheCaseNamed(t *testing.T) {
	found := results(t, suiteTests, "private BLOBS", "no-public-blobs")
	if len(found) != 1 || found[0].Case != "Private blobs" {
		t.Errorf("%v", found)
	}
}

func TestACaseThatFindsAnotherOutcomeFailsWithTheReason(t *testing.T) {
	found := results(t, strings.Replace(suiteTests, "expect: compliant", "expect: Deny", 1), "", "no-public-blobs")
	if found[1].Passed || found[1].Detail != "the if is false, so the resource is compliant" || found[1].Result == nil {
		t.Errorf("%+v", found[1])
	}
}

func TestACaseThatCannotBeEvaluatedFailsWithTheError(t *testing.T) {
	found := results(t, strings.Replace(suiteTests, "parameters: {effect: Audit}", "parameters: {effect: Disabled}", 1), "", "no-public-blobs")
	if found[2].Outcome != "error" || found[2].Passed || !strings.Contains(found[2].Detail, "is not an allowed value of effect") {
		t.Errorf("%+v", found[2])
	}
}

func TestProblemsInATestFileFailWithTheirPlace(t *testing.T) {
	for tests, problem := range map[string]string{
		"cases: [\n":                   "no-public-blobs.yaml",
		"- a\n":                        "a test file is a map with a list of cases",
		"cases: []\nextra: 1\n":        "'extra' is not a key of a test file",
		"parameters: [1]\ncases: []\n": "parameters is a map of names and values",
		"cases: []\n":                  "the file has no cases",
		"cases: [1]\n":                 "a case is a map",
		"cases:\n  - {name: a, expect: Deny, oops: 1, resource: {}}\n":                                                         "'oops' is not a key of a case",
		"cases:\n  - {name: a}\n":                                                                                              "the case has no resource",
		"cases:\n  - {name: a, resource: {}, expect: maybe}\n":                                                                 "expect is an effect, compliant",
		"cases:\n  - {name: a, resource: {}, expect: Deny, related: {}}\n":                                                     "related is a list",
		"cases:\n  - {name: a, resource: RESOURCE_OPEN, expect: Deny}\n  - {name: A, resource: RESOURCE_OPEN, expect: Deny}\n": "another case is named 'A'",
	} {
		details := []string{}
		for _, item := range results(t, tests, "", "no-public-blobs") {
			if !item.Passed {
				details = append(details, item.Detail)
			}
		}
		if !strings.Contains(strings.Join(details, "\n"), problem) {
			t.Errorf("%q: %v", problem, details)
		}
	}
}

func TestADefinitionWithoutTestsOrUnreadableFails(t *testing.T) {
	found := results(t, suiteTests, "", "other")
	if !strings.HasPrefix(found[0].Detail, "no test file named other.yaml") {
		t.Errorf("%s", found[0].Detail)
	}
	_, folder := layout(t, suiteTests, "no-public-blobs")
	bad := write(t, "bad.json", "{")
	suite, err := LoadSuite([]string{bad}, folder)
	if err != nil {
		t.Fatal(err)
	}
	if suite[0].Name() != "bad" || !strings.Contains(suite[0].Problems[0], "bad.json") {
		t.Errorf("%s %v", suite[0].Name(), suite[0].Problems)
	}
	if rows := RunSuite(suite, sharedCatalogue(t), testNow, ""); len(rows) != 2 || rows[0].Definition != "bad" {
		t.Errorf("%+v", rows)
	}
}

func TestAResourceWithoutATypeIsAnErrorRow(t *testing.T) {
	found := results(t, "cases:\n  - {name: a, resource: {name: x}, expect: Deny}\n", "", "no-public-blobs")
	if found[0].Outcome != "error" || !strings.Contains(found[0].Detail, "has no type") {
		t.Errorf("%+v", found[0])
	}
	related := results(t, "cases:\n  - {name: a, resource: RESOURCE_OPEN, related: [1], expect: Deny}\n", "", "no-public-blobs")
	if related[0].Outcome != "error" || !strings.Contains(related[0].Detail, "related resource 1 is not a JSON object") {
		t.Errorf("%+v", related[0])
	}
}

func TestFindingFiles(t *testing.T) {
	definitions, folder := layout(t, suiteTests, "no-public-blobs")
	found, err := FindDefinitions([]string{definitions})
	if err != nil || len(found) != 1 || nameOf(found[0]) != "no-public-blobs.json" {
		t.Errorf("%v %v", found, err)
	}
	single := filepath.Join(definitions, "storage", "no-public-blobs.json")
	if found, _ := FindDefinitions([]string{single}); len(found) != 1 || found[0] != single {
		t.Errorf("%v", found)
	}
	_, err = FindDefinitions([]string{filepath.Join(t.TempDir(), "missing")})
	inputError(t, err, "is neither a file nor a folder")
	_, err = FindDefinitions([]string{t.TempDir()})
	inputError(t, err, "no definition files")
	_, err = FindTests(filepath.Join(t.TempDir(), "missing"))
	inputError(t, err, "is not a folder of test files")
	if err := os.MkdirAll(filepath.Join(folder, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "other", "No-Public-Blobs.yml"), []byte("cases: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = FindTests(folder)
	inputError(t, err, "have one name")
	_, err = LoadSuite([]string{single}, folder)
	inputError(t, err, "have one name")
	_, err = LoadSuite([]string{single}, filepath.Join(definitions, "storage"))
	if err != nil {
		t.Errorf("a folder with no tests holds none: %v", err)
	}
}

func TestPathsAsPathlibWritesAndOrdersThem(t *testing.T) {
	// The paths are written with "/" and given in the system's own form, since a path is
	// written as pathlib writes it on the system it runs on: with "\" on Windows.
	native := filepath.FromSlash
	cases := map[string]string{"a//b/./c/": "a/b/c", "": ".", "./": "."}
	if filepath.Separator == '/' {
		// Only POSIX paths keep a root of exactly two separators.
		cases["//x"], cases["///x"], cases["/"] = "//x", "/x", "/"
	}
	for given, want := range cases {
		if found := pathText(native(given)); found != native(want) {
			t.Errorf("%q: %q, want %q", given, found, native(want))
		}
	}
	if joined(".", "a") != "a" || joined(native("/"), "a") != native("/a") || joined("x", "a") != native("x/a") {
		t.Error("joined")
	}
	if stemOf(native("a/b.tar.gz")) != "b.tar" || suffixOf(native("a/.hidden")) != "" ||
		suffixOf(native("a/b.")) != "" || nameOf(".") != "" {
		t.Error("names")
	}
	paths := []string{native("a-b/x"), native("a/z"), native("a/y/z")}
	byParts(paths)
	if want := native("a/y/z") + "," + native("a/z") + "," + native("a-b/x"); strings.Join(paths, ",") != want {
		t.Errorf("%v", paths)
	}
}
