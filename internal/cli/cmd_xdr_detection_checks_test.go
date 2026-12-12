package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
)

// The twins of the Python's tests/cli/commands/xdr/test_detection_checks.py. Nothing here
// reaches an emulator: the harness's handler answers 404 to any request at all.

// continuousRule is the fake's rule, run continuously: its in~ is then not allowed.
var continuousRule = strings.Replace(kustofake.Rule, "frequency: PT1H", "frequency: PT0S", 1)

// allowedRule is the fake's rule within a continuous rule's limits, whatever its frequency.
var allowedRule = strings.ReplaceAll(kustofake.Rule, "in~", "in")

// typedRule compares an action type Defender never writes.
var typedRule = strings.Replace(allowedRule, `| where FileName == "powershell.exe"`,
	`| where ActionType == "ProcesCreated" and FileName == "powershell.exe"`, 1)

// checkArgs is xdr detections check, and more.
func checkArgs(more ...string) []string {
	return append([]string{"xdr", "detections", "check"}, more...)
}

func TestRulesWithinTheLimitsPass(t *testing.T) {
	rules, _ := kustofake.WriteSuite(t, t.TempDir(), allowedRule, kustofake.Tests)
	h := newHarness(t, nil)
	h.ok(checkArgs(rules)...)
	contains(t, h.err.String(), "1 rule file(s), 0 continuous: 0 error(s), 0 warning(s)")
}

func TestAProblemIsPlacedInTheRuleAndExits3(t *testing.T) {
	rules, _ := kustofake.WriteSuite(t, t.TempDir(), continuousRule, kustofake.Tests)
	h := newHarness(t, nil)
	if code := h.run(checkArgs(rules, "-o", "json")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	want := []map[string]any{{
		"file": filepath.Join(rules, "endpoint", "office-powershell.yaml"), "line": 6.0, "column": 37.0, "severity": "error",
		"rule": "continuous-operator",
		"message": "in~ is not one of the operators a continuous rule may use: write " +
			"=~ ... or =~ ..., or tolower(...) in (...) instead",
	}}
	if found := records(t, h.out.String()); !reflect.DeepEqual(found, want) {
		t.Errorf("%v", found)
	}
	contains(t, h.err.String(), "1 rule file(s), 1 continuous: 1 error(s), 0 warning(s)")
}

func TestTheRulesFolderIsTheDefault(t *testing.T) {
	folder := t.TempDir()
	kustofake.WriteSuite(t, folder, continuousRule, kustofake.Tests)
	t.Chdir(folder)
	h := newHarness(t, nil)
	if code := h.run(checkArgs("-o", "csv")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	written := filepath.Join("rules", "endpoint", "office-powershell.yaml")
	if lines := strings.Split(h.out.String(), "\n"); !strings.HasPrefix(lines[1], written+",6,37,") {
		t.Errorf("%q", lines)
	}
}

func TestNoRuleFilesIsAnError(t *testing.T) {
	rules := filepath.Join(t.TempDir(), "rules")
	if err := os.Mkdir(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	message, hint := problem(h.fails(ExitError, checkArgs(rules)...))
	if message != "there are no rule files to check" || hint != "name rule files or a folder" {
		t.Errorf("%q, hint %q", message, hint)
	}
}

// actionTypesFile is a list of DeviceProcessEvents' action types, as XDRInternals
// publishes one.
func actionTypesFile(t *testing.T, folder string, values ...string) string {
	t.Helper()
	return documentFile(t, folder, "action-types.json",
		`[{"TableName": "DeviceProcessEvents", "ActionTypes": ["`+strings.Join(values, `", "`)+`"]}]`)
}

func TestActionTypesAreCheckedAgainstTheListsGiven(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, typedRule, kustofake.Tests)
	listed := actionTypesFile(t, folder, "ProcessCreated")
	h := newHarness(t, nil)
	if code := h.run(checkArgs(rules, "--action-types", listed, "-o", "json")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	found := records(t, h.out.String())
	if len(found) != 1 || found[0]["line"] != 7.0 || found[0]["column"] != 25.0 || found[0]["rule"] != "action-type" {
		t.Fatalf("%v", found)
	}
	if message, _ := found[0]["message"].(string); !strings.HasSuffix(message, `did you mean "ProcessCreated"?`) {
		t.Errorf("%q", message)
	}
}

func TestASecondListAddsToTheFirst(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, typedRule, kustofake.Tests)
	first := actionTypesFile(t, folder, "ProcessCreated")
	second := documentFile(t, folder, "ours.yaml", "- TableName: DeviceProcessEvents\n  ActionTypes: [ProcesCreated]\n")
	h := newHarness(t, nil)
	h.ok(checkArgs(rules, "--action-types", first, "--action-types", second)...)
}

func TestWithoutListsActionTypesAreNotChecked(t *testing.T) {
	rules, _ := kustofake.WriteSuite(t, t.TempDir(), typedRule, kustofake.Tests)
	h := newHarness(t, nil)
	h.ok(checkArgs(rules)...)
}

// exclusionsFolder is a folder of one exclusions file: the finance host, left out of the
// rules named until expires.
func exclusionsFolder(t *testing.T, folder, expires, rules string) string {
	t.Helper()
	if rules == "" {
		rules = "[office-powershell]"
	}
	path := documentFile(t, folder, "exclusions/hosts.yaml", "exclusions:\n  - kind: hosts\n    values: [finance-pc-07]\n"+
		"    rules: "+rules+"\n    reason: The finance macro host.\n    expires: "+expires+"\n")
	return filepath.Dir(path)
}

func TestExclusionsAreCheckedAgainstTheRules(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, allowedRule, kustofake.Tests)
	exclusions := exclusionsFolder(t, folder, "2099-12-31", "")
	h := newHarness(t, nil)
	h.ok(checkArgs(rules, "--exclusions", exclusions)...)
	contains(t, h.err.String(), "1 rule file(s), 0 continuous, 1 exclusion(s) in 1 file(s): 0 error(s)")
}

func TestAnExpiredExclusionOrAnUnknownRuleExits3(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, allowedRule, kustofake.Tests)
	exclusions := exclusionsFolder(t, folder, "2000-01-01", "[office-powershel]")
	h := newHarness(t, nil)
	if code := h.run(checkArgs(rules, "--exclusions", exclusions, "-o", "json")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	var found [][3]any
	for _, record := range records(t, h.out.String()) {
		found = append(found, [3]any{record["line"], record["severity"], record["message"]})
	}
	want := [][3]any{
		{6.0, "error", "expired on 2000-01-01, so it is not applied: renew it with a new date and reason, or delete it"},
		{4.0, "error", "no rule is named office-powershel, by its id or its file name: did you mean office-powershell?"},
	}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("%v", found)
	}
}

func TestAnExclusionNearItsDateIsAWarning(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, allowedRule, kustofake.Tests)
	exclusions := exclusionsFolder(t, folder, "2027-01-25", "")
	h := newHarness(t, nil)
	// The command's clock, held at one moment: no test reads the real one.
	h.rt.Now = func() time.Time { return time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC) }
	out := h.ok(checkArgs(rules, "--exclusions", exclusions, "-o", "csv")...)
	contains(t, out, `,warning,exclusion,"expires in 10 day(s)`)
	contains(t, h.err.String(), "0 error(s), 1 warning(s)")
}

// The day is UTC's, as the Python's is: late on the 14th in New York is the 15th already.
func TestAnExclusionsDayIsCountedInUTC(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, allowedRule, kustofake.Tests)
	exclusions := exclusionsFolder(t, folder, "2027-01-25", "")
	h := newHarness(t, nil)
	h.rt.Now = func() time.Time { return time.Date(2027, 1, 14, 22, 0, 0, 0, time.FixedZone("EST", -5*3600)) }
	contains(t, h.ok(checkArgs(rules, "--exclusions", exclusions, "-o", "csv")...), `,warning,exclusion,"expires in 10 day(s)`)
}

func TestAnExclusionsPathThatDoesNotExistIsNamed(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	h := newHarness(t, nil)
	missing := filepath.Join(folder, "none")
	message, hint := problem(h.fails(ExitError, checkArgs(rules, "--exclusions", missing)...))
	if message != missing+" does not exist" || hint != "name exclusion files or a folder of them" {
		t.Errorf("%q, hint %q", message, hint)
	}
}

// What follows has no twin in the Python's tests: each was looked at in the Python itself.

func TestTheCheckTableNamesEachProblemsFileLineAndColumn(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, continuousRule, kustofake.Tests)
	exclusions := exclusionsFolder(t, folder, "2000-01-01", "")
	h := newHarness(t, nil)
	if code := h.run(checkArgs(rules, "--exclusions", exclusions, "--sort", "rule:desc", "--unique", "severity")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	lines := strings.Split(strings.TrimSuffix(h.out.String(), "\n"), "\n")
	if len(lines) != 3 || !reflect.DeepEqual(strings.Fields(lines[0]), []string{"FILE", "LINE", "COLUMN", "SEVERITY", "RULE", "MESSAGE"}) {
		t.Fatalf("%q", lines)
	}
	// Both problems are errors, so --unique keeps the first: the exclusion's, sorted first.
	if got := strings.Fields(lines[2])[:5]; !reflect.DeepEqual(got, []string{filepath.Join(exclusions, "hosts.yaml"), "6", "14", "error", "exclusion"}) {
		t.Errorf("%q", lines[2])
	}
	contains(t, h.err.String(), "1 rule file(s), 1 continuous, 1 exclusion(s) in 1 file(s): 2 error(s), 0 warning(s)")
}

func TestARuleFileOrAnActionTypesFileThatIsNotThereIsNamed(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, typedRule, kustofake.Tests)
	h := newHarness(t, nil)
	missing := filepath.Join(folder, "nowhere")
	message, hint := problem(h.fails(ExitError, checkArgs(missing)...))
	if message != missing+" does not exist" || hint != "name rule files or a folder of them" {
		t.Errorf("%q, hint %q", message, hint)
	}
	message, _ = problem(h.fails(ExitError, checkArgs(rules, "--action-types", missing)...))
	contains(t, message, "cannot read "+missing)
	contains(t, usageError(h.fails(ExitUsage, checkArgs(rules, "--strict")...)), "--strict")
	contains(t, usageError(h.fails(ExitUsage, checkArgs(rules, "-o", "yaml")...)), `"yaml" is not one of`)
}

// A list that names no table still has action types checked: only no list at all leaves
// them be.
func TestAListOfNoTablesStillChecksActionTypes(t *testing.T) {
	folder := t.TempDir()
	rules, _ := kustofake.WriteSuite(t, folder, typedRule, kustofake.Tests)
	none := documentFile(t, folder, "none.json", "[]")
	h := newHarness(t, nil)
	h.ok(checkArgs(rules, "--action-types", none)...)
	contains(t, h.err.String(), "1 rule file(s), 0 continuous: 0 error(s), 0 warning(s)")
}
