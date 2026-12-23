package detections

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
)

var (
	testNow   = time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	separator = string(filepath.Separator)
)

func rulesIn(t *testing.T, paths ...string) []string {
	t.Helper()
	found, err := FindRules(paths, "")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func loaded(t *testing.T, rules []string, tests string, options LoadOptions) []RuleTests {
	t.Helper()
	suite, err := LoadTests(rules, tests, DefenderTables(), options)
	if err != nil {
		t.Fatal(err)
	}
	return suite
}

func suiteOf(t *testing.T, folder, rule, tests string) []RuleTests {
	t.Helper()
	rules, testsFolder := kustofake.WriteSuite(t, folder, rule, tests)
	return loaded(t, rulesIn(t, rules), testsFolder, LoadOptions{})
}

// oneOf is the only rule of a suite.
func oneOf(t *testing.T, suite []RuleTests) RuleTests {
	t.Helper()
	if len(suite) != 1 {
		t.Fatalf("%d rules", len(suite))
	}
	return suite[0]
}

// without is each of problems without the folder it was written in.
func without(folder string, problems []string) []string {
	shown := make([]string, len(problems))
	for index, problem := range problems {
		shown[index] = strings.ReplaceAll(problem, folder+separator, "")
	}
	return shown
}

func problemsOf(t *testing.T, tests string) []string {
	t.Helper()
	folder := t.TempDir()
	return without(folder, oneOf(t, suiteOf(t, folder, kustofake.Rule, tests)).Problems)
}

func ran(t *testing.T, fake *kustofake.Fake, suite []RuleTests) ([]CaseResult, error) {
	t.Helper()
	emulator, _ := emulatorOver(t, fake.Handler)
	return RunTests(context.Background(), emulator, suite, DefenderTables(), testNow)
}

func texts(calls []kustofake.Call) []string {
	found := make([]string, len(calls))
	for index, call := range calls {
		found[index] = call.Text
	}
	return found
}

func caseNames(cases []Case) []string {
	names := []string{}
	for _, found := range cases {
		names = append(names, found.Name)
	}
	return names
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Finding rules and their tests ------------------------------------------------------------

func TestRulesAreFoundInFilesAndFoldersOnceEach(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"rules/b/two.yml", "rules/one.yaml", "rules/notes.md", "three.yaml", "rules/b-c/four.yaml", "rules/UP.YAML"} {
		writeFile(t, filepath.Join(folder, filepath.FromSlash(name)), "x: 1\n")
	}
	if err := os.Symlink(filepath.Join(folder, "three.yaml"), filepath.Join(folder, "rules", "linked.yaml")); err != nil {
		t.Skip(err) // Windows lets only some users make links
	}
	if err := os.Symlink(filepath.Join(folder, "rules", "b"), filepath.Join(folder, "rules", "again")); err != nil {
		t.Fatal(err)
	}
	found := rulesIn(t, filepath.Join(folder, "rules"), filepath.Join(folder, "three.yaml"), filepath.Join(folder, "rules")+separator)
	want := []string{"rules/b/two.yml", "rules/b-c/four.yaml", "rules/linked.yaml", "rules/one.yaml", "three.yaml"}
	got := without(folder, found)
	for index := range got {
		got[index] = filepath.ToSlash(got[index])
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("found %v", got)
	}
}

func TestARulePathThatDoesNotExistIsRefused(t *testing.T) {
	_, err := FindRules([]string{filepath.Join(t.TempDir(), "nowhere")}, "")
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "does not exist") || errs.HintOf(err) != "name rule files or a folder of them" {
		t.Errorf("error %v (%s)", err, errs.HintOf(err))
	}
}

func TestATestsFolderThatDoesNotExistIsRefused(t *testing.T) {
	_, err := FindTests(filepath.Join(t.TempDir(), "tests"))
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "there is no tests folder") || !strings.Contains(errs.HintOf(err), "--tests") {
		t.Errorf("error %v (%s)", err, errs.HintOf(err))
	}
	if _, err := LoadTests(nil, filepath.Join(t.TempDir(), "tests"), DefenderTables(), LoadOptions{}); !errs.Is(err, errs.Input) {
		t.Errorf("error %v", err)
	}
}

func TestARuleIsReadWithTheColumnsItMaps(t *testing.T) {
	folder := t.TempDir()
	rule := oneOf(t, suiteOf(t, folder, kustofake.Rule, kustofake.Tests))
	if rule.Name != "office-powershell" || rule.Tests != filepath.Join(folder, "tests", "endpoint", "office-powershell.yaml") ||
		!strings.HasPrefix(rule.Query, "DeviceProcessEvents\n") || rule.Kind != DetectionTests || rule.Written != rule.Query {
		t.Errorf("rule %+v", rule)
	}
	if want := []string{"DeviceId", "DeviceName", "ProcessCommandLine"}; !reflect.DeepEqual(rule.Mapped, want) {
		t.Errorf("mapped %v", rule.Mapped)
	}
	if want := []string{"Word launches PowerShell", "An admin runs PowerShell from a terminal"}; !reflect.DeepEqual(caseNames(rule.Cases), want) {
		t.Errorf("cases %v", caseNames(rule.Cases))
	}
	if len(rule.Problems) != 0 {
		t.Errorf("problems %v", rule.Problems)
	}
}

const excludedHost = `exclusions:
  - kind: hosts
    values: [Finance-PC-07]
    rules: [office-powershell]
    reason: The finance team's macro host.
    expires: 2026-12-31
`

func exclusionsIn(t *testing.T, folder string) []Exclusion {
	t.Helper()
	path := filepath.Join(folder, "exclusions.yaml")
	writeFile(t, path, excludedHost)
	read := ReadExclusions([]string{path})
	if len(read.Notes) != 0 || len(read.Exclusions) != 1 {
		t.Fatalf("exclusions %+v", read)
	}
	return read.Exclusions
}

const excludedLine = `| where tolower(tostring(DeviceId)) !in (@"finance-pc-07") and ` +
	`tolower(tostring(DeviceName)) !in (@"finance-pc-07")`

func TestARuleRunsWithTheExclusionsInForceAppended(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	excluded, found := exclusionsIn(t, folder), rulesIn(t, rules)
	rule := oneOf(t, loaded(t, found, tests, LoadOptions{Excluded: excluded, Today: testNow}))
	if rule.Excluded != excludedLine || !strings.HasSuffix(rule.Query, "ProcessCommandLine\n"+excludedLine) ||
		!strings.HasSuffix(rule.Written, "ProcessCommandLine\n") {
		t.Errorf("excluded %q, query %q", rule.Excluded, rule.Query)
	}
	rule = oneOf(t, loaded(t, found, tests, LoadOptions{Excluded: excluded, Today: testNow.AddDate(0, 0, 30)}))
	if rule.Excluded != "" || !strings.HasSuffix(rule.Query, "ProcessCommandLine\n") {
		t.Errorf("excluded %q, query %q", rule.Excluded, rule.Query)
	}
}

func TestExclusionsNeedTheDayTheyAreAppliedOn(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	_, err := LoadTests(rulesIn(t, rules), tests, DefenderTables(), LoadOptions{Excluded: exclusionsIn(t, folder)})
	if err == nil || !strings.Contains(err.Error(), "give today") {
		t.Errorf("error %v", err)
	}
}

func TestAHuntHasNoExclusionsApplied(t *testing.T) {
	folder := t.TempDir()
	hunts, tests := kustofake.WriteHunts(t, folder, kustofake.Hunt, kustofake.HuntTests)
	hunt := oneOf(t, loaded(t, rulesIn(t, hunts), tests, LoadOptions{Kind: HuntTests, Excluded: exclusionsIn(t, folder), Today: testNow}))
	if hunt.Excluded != "" || hunt.Query != hunt.Written {
		t.Errorf("hunt %+v", hunt)
	}
}

func TestAMissingPathIsNamedAsWhatWasAskedFor(t *testing.T) {
	_, err := FindRules([]string{filepath.Join(t.TempDir(), "nowhere")}, "exclusion files")
	if errs.HintOf(err) != "name exclusion files or a folder of them" {
		t.Errorf("hint %q", errs.HintOf(err))
	}
}

func TestEveryColumnARuleMapsIsFoundOnce(t *testing.T) {
	spec := specOf(t, `
alert:
  custom_details: {Command: ProcessCommandLine, Host: DeviceName, n: 3}
  entity_mappings:
    hosts: [{device_id_column: DeviceId, name_column: DeviceName}]
    files: [{sha1_column: SHA1, name: not a column}]
automated_actions: [{type: isolateDevice, device_id_column: DeviceId, count_column: 3, more: [{deep_column: Deep}]}]
`)
	if found, want := MappedColumns(spec), []string{"DeviceId", "DeviceName", "SHA1", "Deep", "ProcessCommandLine"}; !reflect.DeepEqual(found, want) {
		t.Errorf("mapped %v", found)
	}
	if found := MappedColumns(nil); len(found) != 0 {
		t.Errorf("mapped %v", found)
	}
}

func TestARuleWithNoTestsIsAProblem(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	if err := os.Remove(filepath.Join(tests, "endpoint", "office-powershell.yaml")); err != nil {
		t.Fatal(err)
	}
	rule := oneOf(t, loaded(t, rulesIn(t, rules), tests, LoadOptions{}))
	want := []string{rule.Path + ": no tests; write office-powershell.yaml in " + tests + " or a folder under it"}
	if !reflect.DeepEqual(rule.Problems, want) || rule.Tests != "" {
		t.Errorf("problems %v", rule.Problems)
	}
}

func TestTwoTestFilesForOneRuleAreAProblem(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	writeFile(t, filepath.Join(tests, "more", "office-powershell.yml"), kustofake.Tests)
	rule := oneOf(t, loaded(t, rulesIn(t, rules), tests, LoadOptions{}))
	want := rule.Path + ": 2 test files are named for it: " + filepath.Join(tests, "endpoint", "office-powershell.yaml") + ", " +
		filepath.Join(tests, "more", "office-powershell.yml")
	if len(rule.Problems) != 1 || rule.Problems[0] != want || len(rule.Cases) != 0 {
		t.Errorf("rule %+v", rule)
	}
}

func TestTwoRulesOfOneNameAreAProblemSinceTerraformNamesRulesByFile(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	writeFile(t, filepath.Join(rules, "office-powershell.yml"), kustofake.Rule)
	suite := loaded(t, rulesIn(t, rules), tests, LoadOptions{})
	if len(suite) != 2 {
		t.Fatalf("%d rules", len(suite))
	}
	for _, rule := range suite {
		want := rule.Path + ": another rule file is named office-powershell too, and Terraform names a rule by its file name"
		if len(rule.Problems) == 0 || rule.Problems[0] != want {
			t.Errorf("problems %v", rule.Problems)
		}
	}
}

func TestARuleThatCannotRunIsAProblemAndItsCasesDoNotRun(t *testing.T) {
	for name, tc := range map[string]struct{ text, problem string }{
		"not-yaml":    {"query: [unclosed\n", "not YAML"},
		"no-query":    {"display_name: no query\n", "the rule has no query"},
		"blank-query": {"query: '  '\n", "the rule has no query"},
		"list":        {"- a list\n", "the rule has no query"},
		"empty":       {"", "the input is empty"},
	} {
		t.Run(name, func(t *testing.T) {
			rule := oneOf(t, suiteOf(t, t.TempDir(), tc.text, kustofake.Tests))
			if len(rule.Problems) == 0 || !strings.Contains(rule.Problems[0], tc.problem) || !strings.HasPrefix(rule.Problems[0], rule.Path+": ") {
				t.Fatalf("problems %v", rule.Problems)
			}
			fake := kustofake.New(nil)
			results, err := ran(t, fake, []RuleTests{rule})
			if err != nil || len(results) != 1 || results[0].Case != "" || results[0].Passed || results[0].Ran || len(fake.Queries) != 0 {
				t.Errorf("results %+v, %v", results, err)
			}
		})
	}
}

func TestOnlyTheCasesAskedForAreKept(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	wanted := []string{"An admin runs PowerShell from a terminal"}
	rule := oneOf(t, loaded(t, rulesIn(t, rules), tests, LoadOptions{Cases: wanted}))
	if !reflect.DeepEqual(caseNames(rule.Cases), wanted) {
		t.Errorf("cases %v", caseNames(rule.Cases))
	}
}

// Problems in a test file, each with its line and column -----------------------------------

// caseA is a test file holding one case named a, with lines indented into it.
func caseA(lines ...string) string {
	text := "cases:\n  - name: a\n"
	for _, line := range lines {
		text += "    " + line + "\n"
	}
	return text
}

func TestEachProblemInATestFileIsSaidWithWhereItIs(t *testing.T) {
	alerts := []string{"expect: alert", "rows:"}
	with := func(lines ...string) string { return caseA(append(append([]string{}, alerts...), lines...)...) }
	for name, tc := range map[string]struct{ tests, problem string }{
		"not-yaml":       {"cases: [unclosed\n", "not YAML: the [ never closed by ] at line 1, column 8"},
		"list":           {"- a list\n", ":1:1: a test file is a map with a list of cases"},
		"no-cases":       {"cases: []\n", ":1:1: a test file is a map with a list of cases"},
		"top-key":        {"rule: x\n" + caseA("expect: no_alert"), ":1:1: rule is not a test file's key"},
		"case-text":      {"cases:\n  - just text\n", ":2:5: a case is a map with a name, expect and rows"},
		"no-name":        {"cases:\n  - expect: alert\n", ":2:5: a case needs a name"},
		"expect":         {caseA("expect: yes"), ":3:13: expect is alert or no_alert"},
		"case-key":       {caseA("expect: alert", "cont: 1"), ":4:5: cont is not a case's key; did you mean count?"},
		"count-zero":     {caseA("expect: alert", "count: 0"), ":4:12: count is how many rows the alert has"},
		"count-bool":     {caseA("expect: alert", "count: true"), ":4:12: count is how many rows the alert has"},
		"count-no-alert": {caseA("expect: no_alert", "count: 2"), ":4:12: count goes with expect: alert"},
		"rows-list":      {caseA("expect: alert", "rows: [1]"), ":4:11: rows is a map from a table's name"},
		"table-typo":     {with("  DeviceProcesEvents: []"), ":5:7: there is no table DeviceProcesEvents; did you mean DeviceProcessEvents?"},
		"table-unknown":  {with("  Nonsense: []"), ":5:7: there is no table Nonsense\n"},
		"rows-map":       {with("  EmailEvents: {a: 1}"), ":5:20: EmailEvents holds a list of rows"},
		"row-text":       {with("  EmailEvents: [x]"), ":5:21: a row is a map from a column's name"},
		"column-typo":    {with("  EmailEvents:", "    - Subjet: hi"), ":6:11: EmailEvents has no column Subjet; did you mean Subject?"},
		"value-type":     {with("  EmailEvents:", "    - Timestamp: yesterday"), ":6:22: EmailEvents.Timestamp is a datetime column: 'yesterday' is not a time"},
		"repeated-name":  {caseA("expect: no_alert") + "  - name: a\n    expect: alert\n", ":2:11: another case is named 'a' too"},
		// And what the Python tests leave out.
		"count-float":   {caseA("expect: alert", "count: 1.0"), ":4:12: count is how many rows the alert has: 1 or more\n"},
		"name-blank":    {"cases:\n  - name: ' '\n    expect: alert\n", ":2:5: a case needs a name\n"},
		"name-number":   {"cases:\n  - name: 7\n    expect: alert\n", ":2:5: a case needs a name\n"},
		"expect-number": {caseA("expect: 1"), ":3:13: expect is alert or no_alert\n"},
		"cases-a-map":   {"cases: {a: 1}\n", ":1:1: a test file is a map with a list of cases\n"},
		"column-none":   {with("  EmailEvents:", "    - Zzzzzzzz: hi"), ":6:11: EmailEvents has no column Zzzzzzzz\n"},
	} {
		t.Run(name, func(t *testing.T) {
			found := problemsOf(t, tc.tests)
			said := false
			for _, problem := range found {
				said = said || strings.Contains(problem+"\n", tc.problem)
				if !strings.HasPrefix(problem, filepath.Join("tests", "endpoint", "office-powershell.yaml")) {
					t.Errorf("problem %q", problem)
				}
			}
			if !said {
				t.Errorf("problems %q", found)
			}
		})
	}
}

func TestACountIsKeptInDecimalDigitsHoweverLargeAndHoweverWritten(t *testing.T) {
	for written, count := range map[string]string{"3": "3", "0x10": "16", "+5": "5", "0o17": "15", "99999999999999999999999": "99999999999999999999999"} {
		rule := oneOf(t, suiteOf(t, t.TempDir(), kustofake.Rule, caseA("expect: alert", "count: "+written)))
		if len(rule.Problems) != 0 || len(rule.Cases) != 1 || rule.Cases[0].Count.String() != count {
			t.Errorf("%s: %+v", written, rule)
		}
	}
}

func TestEveryProblemInATestFileIsFoundAtOnce(t *testing.T) {
	tests := "cases:\n  - name: a\n    expect: alert\n    rows:\n      EmailEvents:\n" +
		"        - Subjet: hi\n          Timestamp: soon\n          Subject: 7\n"
	if found := problemsOf(t, tests); len(found) != 3 {
		t.Errorf("problems %q", found)
	}
}

func TestTheGoodCasesOfATestFileWithABadOneAreKept(t *testing.T) {
	rule := oneOf(t, suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests+"  - name: broken\n    expect: maybe\n"))
	want := []string{"Word launches PowerShell", "An admin runs PowerShell from a terminal"}
	if !reflect.DeepEqual(caseNames(rule.Cases), want) || len(rule.Problems) != 1 {
		t.Errorf("rule %+v", rule)
	}
}

func TestATestFileThatIsNotUTF8IsAProblem(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	writeFile(t, filepath.Join(tests, "endpoint", "office-powershell.yaml"), "cases: \xff\n")
	_, err := LoadTests(rulesIn(t, rules), tests, DefenderTables(), LoadOptions{})
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "is not UTF-8") {
		t.Errorf("error %v", err)
	}
}

// Values, by their column's type -----------------------------------------------------------

func whole(digits string) json.Number { return json.Number(digits) }

func TestAValueThatFitsItsColumnIsTaken(t *testing.T) {
	nested := yamltext.Ordered{{Key: "a", Value: []any{whole("1"), "b"}}}
	for _, tc := range []struct {
		kind  string
		held  any
		typed any
	}{
		{"string", "powershell.exe", "powershell.exe"},
		{"string", nil, nil},
		{"int", whole("443"), whole("443")},
		{"int", whole("-2147483648"), whole("-2147483648")},
		{"long", whole("9223372036854775807"), whole("9223372036854775807")},
		{"real", 1.5, 1.5},
		{"real", whole("2"), whole("2")},
		{"decimal", 0.1, 0.1},
		{"bool", false, false},
		{"guid", "8c5a6e1e-9a4b-4c1d-8e7f-0a1b2c3d4e5f", "8c5a6e1e-9a4b-4c1d-8e7f-0a1b2c3d4e5f"},
		{"timespan", "01:30:00", "01:30:00"},
		{"timespan", "-2.04:00:00.5", "-2.04:00:00.5"},
		{"dynamic", nested, nested},
		{"dynamic", "text", "text"},
		{"datetime", "now", When{}},
		{"datetime", "-10m", When{Back: 600}},
		{"datetime", " -1h30m ", When{Back: 5400}},
		{"datetime", "2026-12-01T10:00:00Z", When{Fixed: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}},
		// A type the engine has that the tables do not name is taken as it is.
		{"unknown", whole("5"), whole("5")},
		{"datetime", "-90", When{Back: 90}},
		{"datetime", "2026-12-01T10:00:00.1234567+01:00", When{Fixed: time.Date(2026, 12, 1, 9, 0, 0, 123456000, time.UTC)}},
		{"datetime", "2026-12-01T10", When{Fixed: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}},
		{"datetime", "2026-12-01T1000-0130", When{Fixed: time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)}},
		{"datetime", "2026-12-01T10:00:00.5Z", When{Fixed: time.Date(2026, 12, 1, 10, 0, 0, 500000000, time.UTC)}},
		{"datetime", "2026-12-01T10:00:00,1234567Z", When{Fixed: time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)}},
		// A time with no zone is in UTC, as the Python reads it.
		{"datetime", "2026-12-01T10:00:00.5", When{Fixed: time.Date(2026, 12, 1, 10, 0, 0, 500000000, time.UTC)}},
		// Digits of any script count, as they do to the Python.
		{"datetime", "-\U0001D7D3m", When{Back: 300}},
		{"datetime", "-\u0663h", When{Back: 10800}},
	} {
		typed, err := Typed(tc.kind, tc.held)
		if err != nil || !reflect.DeepEqual(typed, tc.typed) {
			t.Errorf("%s %v: %v, %v", tc.kind, tc.held, typed, err)
		}
	}
}

func TestAValueThatDoesNotFitItsColumnSaysHowToWriteIt(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		held   any
		reason string
	}{
		{"string", whole("443"), "put the value in quotes"},
		{"string", true, "put the value in quotes"},
		{"string", yamltext.Ordered{{Key: "GroupName", Value: "Administrators"}}, `write the JSON as text, in quotes: '{"Key": "value"}'`},
		{"string", []any{"a"}, `write the JSON as text, in quotes: '{"Key": "value"}'`},
		{"int", "443", "'443' is not a whole number"},
		{"int", true, "True is not a whole number"},
		{"int", 1.5, "1.5 is not a whole number"},
		{"int", whole("2147483648"), "2147483648 does not fit in 32 bits"},
		{"long", whole("-9223372036854775809"), "-9223372036854775809 does not fit in 64 bits"},
		{"real", "1.5", "'1.5' is not a number"},
		{"real", false, "False is not a number"},
		{"real", math.Inf(1), "Kusto takes no infinity or nan from JSON: leave the value out"},
		{"real", math.NaN(), "Kusto takes no infinity or nan from JSON: leave the value out"},
		{"bool", "true", "'true' is not true or false"},
		{"guid", "not-a-guid", "'not-a-guid' is not a GUID"},
		{"guid", whole("7"), "7 is not a GUID"},
		{"guid", "8c5a6e1e-9a4b-4c1d-8e7f-0a1b2c3d4e5g", "'8c5a6e1e-9a4b-4c1d-8e7f-0a1b2c3d4e5g' is not a GUID"},
		{"timespan", "1h", "'1h' is not a timespan: write hh:mm:ss or d.hh:mm:ss"},
		{"timespan", "01:30", "'01:30' is not a timespan: write hh:mm:ss or d.hh:mm:ss"},
		{"timespan", "01:30:00.", "'01:30:00.' is not a timespan: write hh:mm:ss or d.hh:mm:ss"},
		{"timespan", ":30:00", "':30:00' is not a timespan: write hh:mm:ss or d.hh:mm:ss"},
		{"datetime", "yesterday", "'yesterday' is not a time: write now, an offset back from now such as -10m, -2h or -1h30m, " +
			"or a time with its zone such as 2026-12-01T10:00:00Z"},
		{"datetime", "-10 minutes", "'-10 minutes' is not a time: " + timeHint},
		{"datetime", "-0m", "'-0m' is not a time: " + timeHint},
		{"datetime", "2026-13-01T00:00:00Z", "'2026-13-01T00:00:00Z' is not a time: " + timeHint},
		{"datetime", "2026-12-01", "'2026-12-01' is not a time: " + timeHint},
		{"datetime", whole("1700000000"), "1700000000 is not a time: " + timeHint},
		{"datetime", "-+5", "'-+5' is not a time: " + timeHint},
		{"datetime", "-1h30", "'-1h30' is not a time: " + timeHint},
		{"datetime", "-999999999999d", "'-999999999999d' is not a time: " + timeHint},
		{"datetime", "1899-12-31T00:00:00Z", "'1899-12-31T00:00:00Z' is not a time: " + timeHint},
		{"datetime", "9999-12-31T23:00:00-05:00", "'9999-12-31T23:00:00-05:00' is not a time: " + timeHint},
		{"datetime", "2026-12-01T10:00:00+24:00", "'2026-12-01T10:00:00+24:00' is not a time: " + timeHint},
		{"datetime", "2026-12-01T10:00:00Zulu", "'2026-12-01T10:00:00Zulu' is not a time: " + timeHint},
		{"datetime", "2026-12-01T10:00:00.+01:00", "'2026-12-01T10:00:00.+01:00' is not a time: " + timeHint},
		{"datetime", "2026-12-01T1:00", "'2026-12-01T1:00' is not a time: " + timeHint},
		{"datetime", "2026-12-01T10:00x", "'2026-12-01T10:00x' is not a time: " + timeHint},
		{"datetime", "2026/12/01T10:00:00Z", "'2026/12/01T10:00:00Z' is not a time: " + timeHint},
		{"datetime", "2026-12-01T10:00x00Z", "'2026-12-01T10:00x00Z' is not a time: " + timeHint},
		{"datetime", "-5x", "'-5x' is not a time: " + timeHint},
		{"datetime", "2026-12-01T10:00:00\n+01:00", `'2026-12-01T10:00:00\n+01:00' is not a time: ` + timeHint},
	} {
		if _, err := Typed(tc.kind, tc.held); err == nil || err.Error() != tc.reason {
			t.Errorf("%s %v: %v", tc.kind, tc.held, err)
		}
	}
}

func TestATimeIsSetWhenTheRunStarts(t *testing.T) {
	if at := (When{Back: 600}).At(testNow); at != "2026-12-07T22:50:00.000000Z" {
		t.Errorf("at %s", at)
	}
	later := time.Date(2026, 12, 1, 13, 0, 0, 0, time.FixedZone("", 3600))
	if at := (When{Fixed: later}).At(testNow); at != "2026-12-01T12:00:00.000000Z" {
		t.Errorf("at %s", at)
	}
	// A time longer ago than a time.Duration holds, and the fraction of a second kept.
	long, _ := Typed("datetime", "-200000d")
	if at := long.(When).At(testNow.Add(123456 * time.Microsecond)); at != "1479-05-09T23:00:00.123456Z" {
		t.Errorf("at %s", at)
	}
}

// Running -------------------------------------------------------------------------------

func TestEachCaseRunsAloneInAScratchDatabase(t *testing.T) {
	fake := kustofake.New(nil)
	results, err := ran(t, fake, suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests))
	want := []CaseResult{
		{Rule: "office-powershell", Case: "Word launches PowerShell", Expect: ExpectAlert, Count: "1", Rows: 1, Ran: true, Passed: true},
		{Rule: "office-powershell", Case: "An admin runs PowerShell from a terminal", Expect: ExpectNoAlert, Ran: true, Passed: true},
	}
	if err != nil || !reflect.DeepEqual(results, want) {
		t.Fatalf("results %+v, %v", results, err)
	}
	commands := texts(fake.Commands)
	if len(commands) != 6 {
		t.Fatalf("commands %q", commands)
	}
	database := fake.Commands[1].Database
	for index, want := range []string{
		".create database " + database + " volatile", ".create tables AADSignInEventsBeta (", ".ingest inline into table DeviceProcessEvents",
		".clear table DeviceProcessEvents data", ".ingest inline into table DeviceProcessEvents", ".drop database " + database,
	} {
		if exact := index == 0 || index == 3 || index == 5; exact && commands[index] != want || !strings.HasPrefix(commands[index], want) {
			t.Errorf("command %d is %.80q, want %q", index, commands[index], want)
		}
	}
	if !strings.Contains(commands[1], "DeviceProcessEvents (['Timestamp']:datetime") {
		t.Errorf("tables %.200q", commands[1])
	}
	// Once on empty tables, to check the query runs at all, then once a case.
	query := strings.Split(strings.Split(kustofake.Rule, "query: |\n")[1], "alert:")[0]
	query = strings.TrimPrefix(strings.ReplaceAll(query, "\n  ", "\n"), "  ")
	if got := texts(fake.Queries); !reflect.DeepEqual(got, []string{query, query, query}) {
		t.Errorf("queries %q", got)
	}
}

func TestRowsAreLoadedAsJSONWithTheirTimesSet(t *testing.T) {
	fake := kustofake.New(nil)
	if _, err := ran(t, fake, suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests)); err != nil {
		t.Fatal(err)
	}
	want := ` with (format='multijson') <| {"Timestamp": "2026-12-07T22:50:00.000000Z", "ReportId": 101, "DeviceId": "device-1", ` +
		`"DeviceName": "finance-pc-07", "InitiatingProcessFileName": "WINWORD.EXE", "FileName": "powershell.exe", ` +
		`"ProcessCommandLine": "powershell.exe -enc SQBFAFgA"}`
	if first := fake.Commands[2].Text; !strings.HasSuffix(first, want) {
		t.Errorf("loaded %q", first)
	}
}

func TestEveryKindOfValueIsWrittenAsPythonWritesJSON(t *testing.T) {
	row := yamltext.Ordered{
		{Key: "A", Value: When{Back: 60}}, {Key: "B", Value: whole("12345678901234567890")}, {Key: "C", Value: 1000.0},
		{Key: "D", Value: "caf\u00e9 \U0001F600\u2028"}, {Key: "E", Value: nil}, {Key: "F", Value: true},
		{Key: "G", Value: yamltext.Ordered{{Key: "k", Value: []any{math.Inf(-1), 1e16, 0.1}}}},
	}
	want := `{"A": "2026-12-07T22:59:00.000000Z", "B": 12345678901234567890, "C": 1000.0, "D": "caf\u00e9 \ud83d\ude00\u2028", ` +
		`"E": null, "F": true, "G": {"k": [-Infinity, 1e+16, 0.1]}}`
	if got := jsontext.Dumps(ingested(row, testNow), 0); got != want {
		t.Errorf("row\n got %s\nwant %s", got, want)
	}
}

func TestSeveralRowsGoInOneLoadALineEachAndAnEmptyTableLoadsNothing(t *testing.T) {
	tests := "cases:\n  - name: two\n    expect: alert\n    count: 2\n    rows:\n" +
		"      EmailEvents: []\n      DeviceProcessEvents:\n" +
		"        - {InitiatingProcessFileName: excel.exe, FileName: powershell.exe}\n" +
		"        - {InitiatingProcessFileName: winword.exe, FileName: powershell.exe}\n"
	fake := kustofake.New(nil)
	results, err := ran(t, fake, suiteOf(t, t.TempDir(), kustofake.Rule, tests))
	loads := []string{}
	for _, command := range texts(fake.Commands) {
		if strings.HasPrefix(command, ".ingest") {
			loads = append(loads, command)
		}
	}
	if err != nil || len(results) != 1 || len(loads) != 1 || !results[0].Passed || results[0].Rows != 2 {
		t.Fatalf("results %+v, loads %q, %v", results, loads, err)
	}
	if lines := strings.Split(strings.Split(loads[0], " <| ")[1], "\n"); len(lines) != 2 {
		t.Errorf("lines %q", lines)
	}
}

func TestACasePassesOnlyWhenItAlertsAsExpectedWithTheColumnsNeeded(t *testing.T) {
	quiet, loud := Case{Name: "c", Expect: ExpectNoAlert}, Case{Name: "c", Expect: ExpectAlert}
	all := []string{"Timestamp", "ReportId", "Sha"}
	for name, tc := range map[string]struct {
		found   Case
		columns []string
		rows    int
		detail  string
	}{
		"quiet":   {quiet, all, 0, ""},
		"noisy":   {quiet, all, 1, "it alerted: the query returned 1 row"},
		"noisier": {quiet, all, 3, "it alerted: the query returned 3 rows"},
		"silent":  {loud, all, 0, "no alert: the query returned no rows"},
		"alerted": {loud, all, 4, ""},
		"count":   {Case{Name: "c", Expect: ExpectAlert, Count: "2"}, all, 3, "the query returned 3 rows, where the test expects 2"},
		"huge": {Case{Name: "c", Expect: ExpectAlert, Count: "99999999999999999999999"}, all, 1,
			"the query returned 1 row, where the test expects 99999999999999999999999"},
		"required": {loud, []string{"Timestamp", "Sha"}, 1, "the result has no ReportId, which Defender needs to raise the alert"},
		"everything": {loud, []string{"ReportId", "Host"}, 0, "no alert: the query returned no rows; the result has no Timestamp, which Defender " +
			"needs to raise the alert; the result has no Sha, which the rule maps"},
	} {
		t.Run(name, func(t *testing.T) {
			passed, said := Verdict(tc.found, []string{"Timestamp", "ReportId"}, []string{"Sha", "ReportId"}, tc.columns, tc.rows)
			if passed != (tc.detail == "") || said != tc.detail {
				t.Errorf("passed %v: %q", passed, said)
			}
		})
	}
}

func refusing(code, message string, line, position int) kustofake.Answer {
	return func(string, kustofake.Tables) httpfake.Reply {
		return kustofake.KustoErrorAt(code, message, line, position)
	}
}

func TestAQueryTheEngineRefusesIsOneFailureWhereItIsAndItsCasesDoNotRun(t *testing.T) {
	folder := t.TempDir()
	fake := kustofake.New(refusing("SYN0002", "Query operator expected.", 2, 3))
	results, err := ran(t, fake, suiteOf(t, folder, kustofake.Rule, kustofake.Tests))
	want := []CaseResult{{
		Rule:   "office-powershell",
		Detail: filepath.Join(folder, "rules", "endpoint", "office-powershell.yaml") + ":6:5: the query failed: SYN0002: Query operator expected.",
	}}
	if err != nil || !reflect.DeepEqual(results, want) || len(fake.Queries) != 1 {
		t.Errorf("results %+v, %v", results, err)
	}
	for _, command := range texts(fake.Commands) {
		if strings.HasPrefix(command, ".ingest") {
			t.Errorf("loaded %q", command)
		}
	}
}

func TestANameTheEngineCannotResolveIsPlacedWithTheNameMeant(t *testing.T) {
	message := "'where' operator: Failed to resolve table or column or scalar or graph expression named 'FileNme'"
	refuse := func(string, kustofake.Tables) httpfake.Reply { return kustofake.KustoError("SEM0100", message) }
	rule := strings.Replace(kustofake.Rule, `| where FileName == "powershell.exe"`, `| where FileNme == "powershell.exe"`, 1)
	results, err := ran(t, kustofake.New(refuse), suiteOf(t, t.TempDir(), rule, kustofake.Tests))
	want := "office-powershell.yaml:7:11: the query failed: SEM0100: " + message + "; did you mean FileName?"
	if err != nil || len(results) != 1 || !strings.HasSuffix(results[0].Detail, want) {
		t.Errorf("results %+v, %v", results, err)
	}
}

// tuned is the suite with an exclusion in force on its rule.
func tuned(t *testing.T, folder string) []RuleTests {
	t.Helper()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	return loaded(t, rulesIn(t, rules), tests, LoadOptions{Excluded: exclusionsIn(t, folder), Today: testNow})
}

func TestAQueryThatRunsButNotWithItsExclusionsLineSaysWhichIsAtFault(t *testing.T) {
	message := "'where' operator: Failed to resolve scalar expression named 'DeviceId'"
	answer := func(query string, tables kustofake.Tables) httpfake.Reply {
		if strings.Contains(query, "!in") {
			return kustofake.KustoError("SEM0100", message)
		}
		return kustofake.OfficePowershell(query, tables)
	}
	folder := t.TempDir()
	fake := kustofake.New(answer)
	results, err := ran(t, fake, tuned(t, folder))
	want := filepath.Join(folder, "rules", "endpoint", "office-powershell.yaml") +
		":4:8: the query runs, but not with the line its exclusions append, " + excludedLine + ": SEM0100: " + message
	if err != nil || len(results) != 1 || results[0].Detail != want {
		t.Fatalf("results %+v, %v", results, err)
	}
	// The query with the line, then alone to see which is at fault; no case runs.
	counts := []int{}
	for _, query := range texts(fake.Queries) {
		counts = append(counts, strings.Count(query, "!in"))
	}
	if !reflect.DeepEqual(counts, []int{2, 0}) {
		t.Errorf("queries %v", counts)
	}
}

func TestAQueryRefusedWithOrWithoutItsExclusionsIsPlacedAsItIsWritten(t *testing.T) {
	fake := kustofake.New(refusing("SYN0002", "Query operator expected.", 2, 3))
	results, err := ran(t, fake, tuned(t, t.TempDir()))
	want := "office-powershell.yaml:6:5: the query failed: SYN0002: Query operator expected."
	if err != nil || len(results) != 1 || !strings.HasSuffix(results[0].Detail, want) || len(fake.Queries) != 2 {
		t.Errorf("results %+v, %v", results, err)
	}
}

func TestAQueryThatFailsOnlyOnACasesRowsFailsThatCaseWhereItIs(t *testing.T) {
	answer := func(_ string, tables kustofake.Tables) httpfake.Reply {
		if len(tables["DeviceProcessEvents"]) > 0 {
			return kustofake.KustoErrorAt("SEM0001", "division by zero", 4, 12)
		}
		return kustofake.Result([]string{"Timestamp"}, nil)
	}
	results, err := ran(t, kustofake.New(answer), suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests))
	if err != nil || len(results) != 2 || results[0].Passed || results[1].Passed || results[0].Ran ||
		results[0].Case != "Word launches PowerShell" || results[1].Case != "An admin runs PowerShell from a terminal" ||
		!strings.HasSuffix(results[0].Detail, "office-powershell.yaml:8:14: the query failed: SEM0001: division by zero") {
		t.Errorf("results %+v, %v", results, err)
	}
}

func TestEachRulesQueryIsCheckedOnTablesEmptiedOfTheLastRulesRows(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	for _, name := range []string{"second", "third"} {
		writeFile(t, filepath.Join(rules, "endpoint", name+".yaml"), kustofake.Rule)
		writeFile(t, filepath.Join(tests, "endpoint", name+".yaml"), kustofake.Tests)
	}
	seen := []int{}
	answer := func(query string, tables kustofake.Tables) httpfake.Reply {
		held := 0
		for _, rows := range tables {
			held += len(rows)
		}
		seen = append(seen, held)
		return kustofake.OfficePowershell(query, tables)
	}
	results, err := ran(t, kustofake.New(answer), loaded(t, rulesIn(t, rules), tests, LoadOptions{}))
	if err != nil || len(results) != 6 {
		t.Fatalf("results %+v, %v", results, err)
	}
	for _, result := range results {
		if !result.Passed {
			t.Errorf("result %+v", result)
		}
	}
	// Each rule's check (every third query) sees no rows, after the last rule's case had one.
	if want := []int{0, 1, 1, 0, 1, 1, 0, 1, 1}; !reflect.DeepEqual(seen, want) {
		t.Errorf("seen %v", seen)
	}
}

func TestRowsTheEngineWillNotLoadFailTheCase(t *testing.T) {
	fake := kustofake.New(nil)
	fake.Refuse(".ingest", kustofake.KustoError("BadRequest_InvalidData", "cannot parse the row"))
	results, err := ran(t, fake, suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests))
	if err != nil || len(results) != 2 || len(fake.Queries) != 1 { // the query's check, before any rows
		t.Fatalf("results %+v, %v", results, err)
	}
	for _, result := range results {
		if result.Detail != "the rows could not be loaded: BadRequest_InvalidData: cannot parse the row" || result.Passed || result.Ran {
			t.Errorf("result %+v", result)
		}
	}
}

var gone = httpfake.Reply{Err: errors.New("gone")}

func TestAnEmulatorThatStopsAnsweringEndsTheRun(t *testing.T) {
	fake := kustofake.New(nil)
	fake.Refuse(".clear", gone)
	results, err := ran(t, fake, suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests))
	if failure := errs.As(err); failure == nil || failure.Kind != errs.API || failure.Status != 0 || !strings.Contains(err.Error(), "failed after 1 attempts") {
		t.Errorf("error %v", err)
	}
	// The case before it ran, and is among the results.
	if len(results) != 1 || !results[0].Passed {
		t.Errorf("results %+v", results)
	}
	stopped := kustofake.New(func(string, kustofake.Tables) httpfake.Reply { return gone })
	if results, err := ran(t, stopped, suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests)); !errs.Is(err, errs.API) || len(results) != 0 {
		t.Errorf("results %+v, %v", results, err)
	}
	for _, start := range []string{".create tables", ".ingest", ".create database"} {
		fake := kustofake.New(nil)
		fake.Refuse(start, gone)
		if _, err := ran(t, fake, suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests)); !errs.Is(err, errs.API) {
			t.Errorf("%s: %v", start, err)
		}
	}
}

func TestAnEmulatorThatStopsAnsweringDuringACaseEndsTheRun(t *testing.T) {
	answer := func(query string, tables kustofake.Tables) httpfake.Reply {
		if len(tables["DeviceProcessEvents"]) > 0 {
			return gone
		}
		return kustofake.OfficePowershell(query, tables)
	}
	if _, err := ran(t, kustofake.New(answer), suiteOf(t, t.TempDir(), kustofake.Rule, kustofake.Tests)); !errs.Is(err, errs.API) {
		t.Errorf("error %v", err)
	}
	// And one that stops while the query alone is tried, to see which line is at fault.
	tries := 0
	answer = func(string, kustofake.Tables) httpfake.Reply {
		if tries++; tries > 1 {
			return gone
		}
		return kustofake.KustoError("SEM0100", "no")
	}
	if _, err := ran(t, kustofake.New(answer), tuned(t, t.TempDir())); !errs.Is(err, errs.API) || errs.As(err).Status != 0 {
		t.Errorf("error %v", err)
	}
}

func TestAnEmulatorThatStopsAnsweringBetweenRulesEndsTheRun(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, caseA("expect: no_alert", "rows:", "  DeviceProcessEvents:", "    - {FileName: cmd.exe}"))
	writeFile(t, filepath.Join(rules, "endpoint", "second.yaml"), kustofake.Rule)
	writeFile(t, filepath.Join(tests, "endpoint", "second.yaml"), kustofake.Tests)
	fake := kustofake.New(nil)
	fake.Refuse(".clear", gone)
	results, err := ran(t, fake, loaded(t, rulesIn(t, rules), tests, LoadOptions{}))
	// The first rule's one case ran; the tables could not be emptied for the second rule.
	if !errs.Is(err, errs.API) || len(results) != 1 || !results[0].Passed || len(fake.Queries) != 2 {
		t.Errorf("results %+v, %v", results, err)
	}
}

func TestARuleWhoseQueryIsNotPlacedFailsAtItsFilesStart(t *testing.T) {
	rule := RuleTests{Name: "made", Path: "made.yaml", Kind: DetectionTests, Query: "Nothing\n| take 1", Cases: []Case{{Name: "c", Expect: ExpectAlert}}}
	fake := kustofake.New(refusing("SYN0002", "Query operator expected.", 2, 3))
	results, err := ran(t, fake, []RuleTests{rule})
	want := []CaseResult{{Rule: "made", Detail: "made.yaml:1:1: the query failed: SYN0002: Query operator expected. (line 2, position 3 of the query)"}}
	if err != nil || !reflect.DeepEqual(results, want) {
		t.Errorf("results %+v, %v", results, err)
	}
}

func TestARuleFileThatIsNotUTF8IsAProblem(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	writeFile(t, filepath.Join(rules, "endpoint", "office-powershell.yaml"), "query: caf\xe9\n")
	rule := oneOf(t, loaded(t, rulesIn(t, rules), tests, LoadOptions{}))
	if len(rule.Problems) != 1 || !strings.Contains(rule.Problems[0], "UTF-8") || rule.Query != "" {
		t.Errorf("rule %+v", rule)
	}
}

func TestProblemsComeBeforeTheCasesThatCouldRun(t *testing.T) {
	tests := kustofake.Tests + "  - name: broken\n    expect: maybe\n"
	results, err := ran(t, kustofake.New(nil), suiteOf(t, t.TempDir(), kustofake.Rule, tests))
	if err != nil || len(results) != 3 || results[0].Case != "" || results[0].Passed || !results[1].Passed || !results[2].Passed ||
		!strings.HasSuffix(results[0].Detail, ":25:13: expect is alert or no_alert") {
		t.Errorf("results %+v, %v", results, err)
	}
}

// Hunts ------------------------------------------------------------------------------------

func huntsOf(t *testing.T, folder, hunt, tests string) []RuleTests {
	t.Helper()
	hunts, testsFolder := kustofake.WriteHunts(t, folder, hunt, tests)
	return loaded(t, rulesIn(t, hunts), testsFolder, LoadOptions{Kind: HuntTests})
}

func TestAHuntIsReadWithItsCasesAndMapsNoColumns(t *testing.T) {
	hunt := oneOf(t, huntsOf(t, t.TempDir(), kustofake.Hunt+"alert:\n  custom_details:\n    Parent: Parent\n", kustofake.HuntTests))
	if hunt.Name != "rare-parent-of-shell" || hunt.Kind != HuntTests || len(hunt.Problems) != 0 || len(hunt.Mapped) != 0 || len(hunt.Cases) != 2 {
		t.Fatalf("hunt %+v", hunt)
	}
	first, second := hunt.Cases[0], hunt.Cases[1]
	if first.Name != "A parent seen on one device" || first.Expect != ExpectRows || first.Count != "1" ||
		!reflect.DeepEqual(first.Columns, []string{"InitiatingProcessFileName", "Devices"}) {
		t.Errorf("case %+v", first)
	}
	if second.Name != "Nothing starts a shell" || second.Expect != ExpectNoRows || second.Count != "" || len(second.Columns) != 0 {
		t.Errorf("case %+v", second)
	}
}

func TestAHuntsResultNeedsNoneOfTheColumnsAnAlertNeeds(t *testing.T) {
	results, err := ran(t, kustofake.New(kustofake.RareParents), huntsOf(t, t.TempDir(), kustofake.Hunt, kustofake.HuntTests))
	want := []CaseResult{
		{Rule: "rare-parent-of-shell", Case: "A parent seen on one device", Expect: ExpectRows, Count: "1", Rows: 1, Ran: true, Passed: true},
		{Rule: "rare-parent-of-shell", Case: "Nothing starts a shell", Expect: ExpectNoRows, Ran: true, Passed: true},
	}
	if err != nil || !reflect.DeepEqual(results, want) {
		t.Errorf("results %+v, %v", results, err)
	}
}

func TestEachProblemInAHuntsTestFileIsSaidWithWhereItIs(t *testing.T) {
	file := filepath.Join("tests", "hunts", "endpoint", "rare-parent-of-shell.yaml")
	for name, tc := range map[string]struct{ written, problem string }{
		"alert":          {"    expect: alert\n", ":4:13: expect is rows or no_rows"},
		"count-quiet":    {"    expect: no_rows\n    count: 2\n", ":5:12: count goes with expect: rows"},
		"count-zero":     {"    expect: rows\n    count: 0\n", ":5:12: count is how many rows the hunt returns: 1 or more"},
		"columns-text":   {"    expect: rows\n    columns: Devices\n", ":5:14: columns is a list of the columns the result must have"},
		"columns-number": {"    expect: rows\n    columns: [Devices, 3]\n", ":5:14: columns is a list of the columns the result must have"},
		"columns-none":   {"    expect: rows\n    columns: []\n", ":5:14: columns is a list of the columns the result must have"},
		"columns-blank":  {"    expect: rows\n    columns: [' ']\n", ":5:14: columns is a list of the columns the result must have"},
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			hunt := oneOf(t, huntsOf(t, folder, kustofake.Hunt, "cases:\n  - name: c\n    rows: {}\n"+tc.written))
			if found := without(folder, hunt.Problems); !reflect.DeepEqual(found, []string{file + tc.problem}) {
				t.Errorf("problems %q", found)
			}
		})
	}
}

func TestColumnsAreAHuntsCaseKeyAndNotARules(t *testing.T) {
	found := problemsOf(t, strings.Replace(kustofake.Tests, "    count: 1\n", "    count: 1\n    columns: [DeviceId]\n", 1))
	if len(found) != 1 || !strings.HasPrefix(found[0], filepath.Join("tests", "endpoint", "office-powershell.yaml:6:5: ")) ||
		!strings.HasSuffix(found[0], "columns is not a case's key") {
		t.Errorf("problems %q", found)
	}
}

func TestTwoHuntsOfOneNameAreAProblem(t *testing.T) {
	hunts, tests := kustofake.WriteHunts(t, t.TempDir(), kustofake.Hunt, kustofake.HuntTests)
	writeFile(t, filepath.Join(hunts, "email", "rare-parent-of-shell.yaml"), kustofake.Hunt)
	suite := loaded(t, rulesIn(t, hunts), tests, LoadOptions{Kind: HuntTests})
	want := "another hunt file is named rare-parent-of-shell too, and a hunt's tests are found by its file name"
	if len(suite) != 2 || len(suite[0].Problems) == 0 || !strings.HasSuffix(suite[0].Problems[0], want) {
		t.Errorf("suite %+v", suite)
	}
}

func TestAHuntWithNoQueryIsAProblem(t *testing.T) {
	hunt := oneOf(t, huntsOf(t, t.TempDir(), "title: nothing to run\n", kustofake.HuntTests))
	if !reflect.DeepEqual(hunt.Problems, []string{hunt.Path + ": the hunt has no query"}) {
		t.Errorf("problems %q", hunt.Problems)
	}
}

func TestAHuntsCasePassesWhenItReturnsWhatTheCaseSays(t *testing.T) {
	for name, tc := range map[string]struct {
		found  Case
		rows   int
		detail string
	}{
		"rows":    {Case{Name: "c", Expect: ExpectRows}, 2, ""},
		"none":    {Case{Name: "c", Expect: ExpectRows}, 0, "the query returned no rows"},
		"quiet":   {Case{Name: "c", Expect: ExpectNoRows}, 0, ""},
		"noisy":   {Case{Name: "c", Expect: ExpectNoRows}, 2, "the query returned 2 rows, where the test expects none"},
		"count":   {Case{Name: "c", Expect: ExpectRows, Count: "3"}, 1, "the query returned 1 row, where the test expects 3"},
		"columns": {Case{Name: "c", Expect: ExpectRows, Columns: []string{"A", "Devices"}}, 1, "the result has no Devices, which the case expects"},
	} {
		t.Run(name, func(t *testing.T) {
			if passed, said := Verdict(tc.found, nil, nil, []string{"A"}, tc.rows); passed != (tc.detail == "") || said != tc.detail {
				t.Errorf("passed %v: %q", passed, said)
			}
		})
	}
}

// Inputs and output rows: the keys Copilot agents' queries add -------------------------------

var queries = TestKind{
	Noun: "query", Found: ExpectRows, Nothing: ExpectNoRows, Columns: true, Inputs: true,
	NamedBy: "a query's tests are found by its name", Counted: "how many rows the query returns", Plural: "queries",
}

// queryTests is a query's tests as the file holding cases gives them.
func queryTests(t *testing.T, cases string, only ...string) RuleTests {
	t.Helper()
	folder := t.TempDir()
	path := filepath.Join(folder, "q.yaml")
	if err := os.WriteFile(path, []byte(cases), 0o600); err != nil {
		t.Fatal(err)
	}
	rule := RuleTests{Name: "q", Path: "q.kql", Kind: queries}
	if err := ReadTests(&rule, []string{path}, folder, DefenderTables(), only); err != nil {
		t.Fatal(err)
	}
	return rule
}

func TestACaseGivesInputsAsTextAndOutputRows(t *testing.T) {
	rule := queryTests(t, "cases:\n  - name: a\n"+
		"    inputs: {Hours: 4, Strict: true, Off: false, Name: ana, Ratio: 0.5}\n"+
		"    expect: rows\n    output:\n      - {DeviceName: web01, Devices: 2}\n"+
		"  - name: b\n    expect: no_rows\n", "a")
	if len(rule.Problems) != 0 || len(rule.Cases) != 1 {
		t.Fatalf("problems %q, cases %+v", rule.Problems, rule.Cases)
	}
	inputs := yamltext.Ordered{
		{Key: "Hours", Value: "4"}, {Key: "Strict", Value: "true"}, {Key: "Off", Value: "false"}, {Key: "Name", Value: "ana"}, {Key: "Ratio", Value: "0.5"},
	}
	output := []yamltext.Ordered{{{Key: "DeviceName", Value: "web01"}, {Key: "Devices", Value: json.Number("2")}}}
	if found := rule.Cases[0]; !reflect.DeepEqual(found.Inputs, inputs) || !reflect.DeepEqual(found.Output, output) {
		t.Errorf("case %+v", found)
	}
	if queries.Nouns() != "queries" || HuntTests.Nouns() != "hunts" {
		t.Errorf("nouns %s and %s", queries.Nouns(), HuntTests.Nouns())
	}
}

func TestInputsAndOutputThatCannotBeUsed(t *testing.T) {
	for name, tc := range map[string]struct{ written, problem string }{
		"inputs-list":   {"    inputs: [a]\n    expect: rows\n", "inputs is a map from an input's name to its value"},
		"input-list":    {"    inputs: {A: [1]}\n    expect: rows\n", "A is a value written as text or a number"},
		"input-none":    {"    inputs: {A: null}\n    expect: rows\n", "A is a value written as text or a number"},
		"output-map":    {"    expect: rows\n    output: {A: 1}\n", "output is a list of rows, each the columns"},
		"output-blank":  {"    expect: rows\n    output: [{}]\n", "output is a list of rows, each the columns"},
		"output-none":   {"    expect: rows\n    output: []\n", "output is a list of rows, each the columns"},
		"output-unused": {"    expect: no_rows\n    output: [{A: 1}]\n", "output goes with expect: rows"},
	} {
		if found := queryTests(t, "cases:\n  - name: a\n"+tc.written).Problems; len(found) != 1 || !strings.Contains(found[0], tc.problem) {
			t.Errorf("%s: problems %q", name, found)
		}
	}
}

func TestInputsAreNotAHuntsCaseKey(t *testing.T) {
	hunt := oneOf(t, huntsOf(t, t.TempDir(), kustofake.Hunt, strings.Replace(kustofake.HuntTests, "    count: 1\n", "    inputs: {A: 1}\n", 1)))
	if len(hunt.Problems) != 1 || !strings.HasSuffix(hunt.Problems[0], "inputs is not a case's key") {
		t.Errorf("problems %q", hunt.Problems)
	}
}

func TestACaseRunsTheQueryItFilledAndItsOutputIsMatched(t *testing.T) {
	rule := queryTests(t, "cases:\n"+
		"  - name: matched\n    expect: rows\n    output: [{Devices: 2}]\n"+
		"  - name: missed\n    expect: rows\n    output: [{Devices: 3}]\n")
	rule.Query = "T | where X > {{Hours}}"
	for index := range rule.Cases {
		rule.Cases[index].Query = "T | where X > 4"
	}
	seen := []string{}
	fake := kustofake.New(func(query string, _ kustofake.Tables) httpfake.Reply {
		seen = append(seen, query)
		return kustofake.Result([]string{"Devices"}, [][]any{{2}})
	})
	results, err := ran(t, fake, []RuleTests{rule})
	if err != nil || len(results) != 2 || !results[0].Passed || results[1].Passed ||
		!strings.HasPrefix(results[1].Detail, "no result row matches output[0] {Devices: 3}") {
		t.Errorf("results %+v, %v", results, err)
	}
	if want := []string{"T | where X > 4", "T | where X > 4", "T | where X > 4"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("ran %q", seen)
	}
}

func TestAFilledQueryTheEngineRefusesIsSaidAsFilled(t *testing.T) {
	rule := queryTests(t, "cases:\n  - name: a\n    expect: rows\n")
	rule.Query, rule.Cases[0].Query = "T | take {{Count}}", "T | take x"
	refusing := kustofake.New(func(string, kustofake.Tables) httpfake.Reply {
		return kustofake.KustoErrorAt("SYN0002", "A recognition error", 1, 9)
	})
	results, err := ran(t, refusing, []RuleTests{rule})
	want := "q.kql:1:1: the query failed: SYN0002: A recognition error (line 1, position 9 of the query)"
	if err != nil || len(results) != 1 || results[0].Passed || results[0].Detail != want {
		t.Errorf("results %+v, %v", results, err)
	}
}

func TestWithNoTablesNoneAreMade(t *testing.T) {
	fake := kustofake.New(func(string, kustofake.Tables) httpfake.Reply {
		return kustofake.Result([]string{"print_0"}, [][]any{{1}})
	})
	emulator, _ := emulatorOver(t, fake.Handler)
	suite := []RuleTests{{Name: "one", Query: "print 1", Kind: HuntTests, Cases: []Case{{Name: "a row", Expect: "rows"}}}}
	results, err := RunTests(context.Background(), emulator, suite, Tables{}, testNow)
	if err != nil || len(results) != 1 || !results[0].Passed {
		t.Errorf("%+v, %v", results, err)
	}
	for _, command := range texts(fake.Commands) {
		if strings.HasPrefix(command, ".create tables") {
			t.Errorf("sent %q", command)
		}
	}
}
