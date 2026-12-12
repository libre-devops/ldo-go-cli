package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
)

// The twins of the Python's tests/cli/commands/xdr/test_detection_tests.py, on the fake
// emulator: no test here needs a real one.

// testArgs is xdr detections test on rules with its tests in tests, and more.
func testArgs(rules, tests string, more ...string) []string {
	return append([]string{"xdr", "detections", "test", rules, "--tests", tests}, more...)
}

// scratchPrefix is how the run's own database is named: the command's name, as Kusto takes
// one.
var scratchPrefix = strings.ReplaceAll(brand.Command, "-", "_") + "_"

func TestEachCaseIsARowAndAllPassingExits0(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	kusto := kustofake.New(nil)
	h := newHarness(t, kusto.Handler)
	out := h.ok(testArgs(rules, tests, "-o", "csv")...)
	want := []string{
		"RULE,CASE,EXPECT,ROWS,RESULT,DETAIL",
		"office-powershell,Word launches PowerShell,alert (1),1,pass,",
		"office-powershell,An admin runs PowerShell from a terminal,no alert,0,pass,",
	}
	if got := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	contains(t, h.err.String(), "1 rules: 2 passed, 0 failed")
	if last := kusto.Commands[len(kusto.Commands)-1].Text; !strings.HasPrefix(last, ".drop database "+scratchPrefix) {
		t.Errorf("the last command was %q", last)
	}
}

func TestAFailingCaseOrAProblemExits3(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests+"  - name: broken\n    expect: maybe\n")
	kusto := kustofake.New(func(string, kustofake.Tables) httpfake.Reply {
		return kustofake.Result([]string{"Timestamp"}, [][]any{{"2026-12-07"}})
	})
	h := newHarness(t, kusto.Handler)
	if code := h.run(testArgs(rules, tests, "-o", "json")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	found := records(t, h.out.String())
	written := filepath.Join(tests, "endpoint", "office-powershell.yaml")
	want := map[string]any{"rule": "office-powershell", "case": nil, "expect": nil, "count": nil, "rows": nil, "passed": false,
		"detail": written + ":25:13: expect is alert or no_alert"}
	if !reflect.DeepEqual(found[0], want) {
		t.Errorf("%v", found[0])
	}
	if found[1]["case"] != "Word launches PowerShell" || found[1]["count"] != 1.0 || found[1]["rows"] != 1.0 {
		t.Errorf("%v", found[1])
	}
	if detail, _ := found[1]["detail"].(string); !strings.HasPrefix(detail, "the result has no DeviceId, which Defender needs") {
		t.Errorf("%q", detail)
	}
	if detail := found[2]["detail"]; detail != "it alerted: the query returned 1 row; the result has no DeviceId, which Defender needs "+
		"to raise the alert; the result has no ReportId, which Defender needs to raise the "+
		"alert; the result has no DeviceName, which the rule maps; the result has no "+
		"ProcessCommandLine, which the rule maps" {
		t.Errorf("%q", detail)
	}
	contains(t, h.err.String(), "1 rules: 0 passed, 3 failed")
}

func TestOneCaseCanBeRunByName(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	h := newHarness(t, kustofake.New(nil).Handler)
	name := "An admin runs PowerShell from a terminal"
	out := h.ok(testArgs(rules, tests, "--case", name, "-o", "tsv")...)
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 1 || strings.Split(lines[0], "\t")[1] != name {
		t.Errorf("%q", out)
	}
}

func TestTablesOfYourOwnCanBeTestedToo(t *testing.T) {
	folder := t.TempDir()
	rule := "query: MyTable | project Timestamp, ReportId\n"
	cases := "cases:\n  - name: mine\n    expect: alert\n    rows:\n      MyTable:\n        - Detail: x\n"
	rules, tests := kustofake.WriteSuite(t, folder, rule, cases)
	tables := documentFile(t, folder, "tables.json",
		`{"tables": {"MyTable": {"Timestamp": "datetime", "ReportId": "long", "Detail": "string"}}}`)
	kusto := kustofake.New(func(string, kustofake.Tables) httpfake.Reply {
		return kustofake.Result([]string{"Timestamp", "ReportId"}, [][]any{{nil, 1}})
	})
	h := newHarness(t, kusto.Handler)
	h.ok(testArgs(rules, tests, "--tables", tables, "-o", "csv")...)
	contains(t, kusto.Commands[2].Text, "MyTable (['Timestamp']:datetime, ['ReportId']:long, ['Detail']:string)")
	_, loaded, _ := strings.Cut(kusto.Commands[3].Text, " <| ")
	var row map[string]any
	if err := json.Unmarshal([]byte(loaded), &row); err != nil || !reflect.DeepEqual(row, map[string]any{"Detail": "x"}) {
		t.Errorf("%q: %v", loaded, err)
	}
}

func TestTheRuleFolderAndTheTestsFolderMustBeThere(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	empty := filepath.Join(folder, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, kustofake.New(nil).Handler)
	for _, c := range []struct {
		args          []string
		message, hint string
	}{
		{testArgs(filepath.Join(folder, "nowhere"), tests), filepath.Join(folder, "nowhere") + " does not exist",
			"name rule files or a folder of them"},
		{testArgs(rules, filepath.Join(folder, "elsewhere")), "there is no tests folder " + filepath.Join(folder, "elsewhere"),
			"give the folder holding the rules' tests with --tests"},
		{testArgs(empty, tests), "there are no rule files to test", "name rule files or a folder"},
	} {
		if message, hint := problem(h.fails(ExitError, c.args...)); message != c.message || hint != c.hint {
			t.Errorf("%v: %q, hint %q", c.args, message, hint)
		}
	}
}

func TestOnlyAnEmulatorOnThisMachineIsUsed(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	kusto := kustofake.New(nil)
	h := newHarness(t, kusto.Handler)
	message, hint := problem(h.fails(ExitError, testArgs(rules, tests, "--engine", "https://kusto.example.com")...))
	if message != "https://kusto.example.com is not on this machine: the tests run only in a Kusto emulator here" {
		t.Errorf("%q", message)
	}
	contains(t, hint, "docker run -d -e ACCEPT_EULA=Y")
	if len(kusto.Commands) != 0 {
		t.Errorf("%v", kusto.Commands)
	}
}

func TestTheEngineCanBeSetInTheEnvironment(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	h := newHarness(t, kustofake.New(nil).Handler)
	h.env[brand.EnvVar("KUSTO_ENGINE")] = "http://127.0.0.1:18080"
	h.ok(testArgs(rules, tests)...)
	if first := h.transport.Seen()[0].URL.String(); first != "http://127.0.0.1:18080/v1/rest/mgmt" {
		t.Errorf("%q", first)
	}
	// The option wins, and a variable set to nothing is no address at all.
	h.ok(testArgs(rules, tests, "--engine", "http://[::1]:28080")...)
	seen := h.transport.Seen()
	if last := seen[len(seen)-1].URL.String(); last != "http://[::1]:28080/v1/rest/mgmt" {
		t.Errorf("%q", last)
	}
	h.env[brand.EnvVar("KUSTO_ENGINE")] = ""
	h.ok(testArgs(rules, tests)...)
	seen = h.transport.Seen()
	if last := seen[len(seen)-1].URL.String(); last != kustofake.Engine+"/v1/rest/mgmt" {
		t.Errorf("%q", last)
	}
}

func TestAnEmulatorThatIsNotRunningExits1SayingHowToStartOne(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	h := newHarness(t, func(*http.Request) httpfake.Reply { return httpfake.Reply{Err: errors.New("refused")} })
	message, hint := problem(h.fails(ExitError, testArgs(rules, tests)...))
	if !strings.HasSuffix(message, "is the Kusto emulator running?") {
		t.Errorf("%q", message)
	}
	contains(t, hint, "start the Kusto emulator on this machine")
	if h.out.Len() != 0 {
		t.Errorf("stdout %q", h.out)
	}
}

// An emulator that stops answering part way ends the run with its error: the cases that
// ran before it are not shown as if they were the whole of it.
func TestAnEmulatorThatStopsAnsweringShowsNothing(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	kusto := kustofake.New(func(string, kustofake.Tables) httpfake.Reply { return httpfake.Reply{Err: errors.New("gone")} })
	h := newHarness(t, kusto.Handler)
	message, _ := problem(h.fails(ExitError, testArgs(rules, tests, "-o", "json")...))
	contains(t, message, "Kusto emulator: POST /v1/rest/query failed after 1 attempts")
	if h.out.Len() != 0 || strings.Contains(h.err.String(), "passed") {
		t.Errorf("stdout %q, stderr %q", h.out, h.err)
	}
}

func TestAQueryTheEngineRefusesIsOneFailureAtItsPlaceInTheRule(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests)
	kusto := kustofake.New(func(string, kustofake.Tables) httpfake.Reply {
		return kustofake.KustoErrorAt("SYN0002", "Query operator expected.", 2, 3)
	})
	h := newHarness(t, kusto.Handler)
	if code := h.run(testArgs(rules, tests, "-o", "json")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	rule := filepath.Join(rules, "endpoint", "office-powershell.yaml")
	want := []map[string]any{{"rule": "office-powershell", "case": nil, "expect": nil, "count": nil, "rows": nil, "passed": false,
		"detail": rule + ":6:5: the query failed: SYN0002: Query operator expected."}}
	if found := records(t, h.out.String()); !reflect.DeepEqual(found, want) {
		t.Errorf("%v", found)
	}
}

func TestAnUnknownOptionOfDetectionsTestIsAUsageError(t *testing.T) {
	h := newHarness(t, kustofake.New(nil).Handler)
	contains(t, usageError(h.fails(ExitUsage, "xdr", "detections", "test", "--cases", "x")), "--cases")
}

// excludedHosts is an exclusions file: one in force for every rule, and one past its date.
const excludedHosts = `exclusions:
  - kind: hosts
    values: [Finance-PC-07]
    rules: ["*"]
    reason: The finance team's macro host.
    expires: 2099-12-31
  - kind: hosts
    values: [old-pc]
    rules: ["*"]
    reason: Retired.
    expires: 2000-01-01
`

func TestEachRuleRunsWithTheExclusionsInForce(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	kusto := kustofake.New(nil)
	h := newHarness(t, kusto.Handler)
	excluded := documentFile(t, folder, "exclusions.yaml", excludedHosts)
	h.ok(testArgs(rules, tests, "--exclusions", excluded)...)
	contains(t, h.err.String(), "1 exclusion(s) in force, applied to 1 rule(s)")
	line := `| where tolower(tostring(DeviceId)) !in (@"finance-pc-07") and ` +
		`tolower(tostring(DeviceName)) !in (@"finance-pc-07")`
	if len(kusto.Queries) == 0 {
		t.Fatal("no query ran")
	}
	for _, query := range kusto.Queries {
		if !strings.HasSuffix(query.Text, line) {
			t.Errorf("%q", query.Text)
		}
	}
}

func TestAnExclusionFileThatCannotBeUsedStopsTheRun(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	kusto := kustofake.New(nil)
	h := newHarness(t, kusto.Handler)
	excluded := documentFile(t, folder, "exclusions.yaml", strings.Replace(excludedHosts, "kind: hosts", "kind: host", 1))
	message, hint := problem(h.fails(ExitError, testArgs(rules, tests, "--exclusions", excluded)...))
	if message != excluded+":2:11: host is not an entity mapping group: did you mean hosts?" {
		t.Errorf("%q", message)
	}
	if hint != "run "+brand.Suggest("xdr detections check --exclusions")+" to see every problem" {
		t.Errorf("%q", hint)
	}
	if len(kusto.Commands) != 0 {
		t.Errorf("%v", kusto.Commands)
	}
}

// What follows has no twin in the Python's tests: each was looked at in the Python itself.

// An exclusions file is read before anything else is looked for, a path that is not there
// is named for what it should hold, and exclusions that name nothing are not counted.
func TestExclusionsAreReadFirst(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	h := newHarness(t, kustofake.New(nil).Handler)
	missing := filepath.Join(folder, "none")
	message, hint := problem(h.fails(ExitError, testArgs(filepath.Join(folder, "nowhere"), tests, "--exclusions", missing)...))
	if message != missing+" does not exist" || hint != "name exclusion files or a folder of them" {
		t.Errorf("%q, hint %q", message, hint)
	}
	empty := documentFile(t, folder, "empty.yaml", "exclusions: []\n")
	h.ok(testArgs(rules, tests, "--exclusions", empty)...)
	if strings.Contains(h.err.String(), "in force") {
		t.Errorf("%q", h.err)
	}
}

func TestTheTableShowsEachCaseAndAProblemWithNoCase(t *testing.T) {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests+"  - name: broken\n    expect: maybe\n")
	h := newHarness(t, kustofake.New(nil).Handler)
	if code := h.run(testArgs(rules, tests)...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	lines := strings.Split(strings.TrimSuffix(h.out.String(), "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("%q", lines)
	}
	if got := strings.Fields(lines[0]); !reflect.DeepEqual(got, []string{"RULE", "CASE", "EXPECT", "ROWS", "RESULT", "DETAIL"}) {
		t.Errorf("%q", lines[0])
	}
	// The problem has no case, expectation or rows: a dash for each.
	if got := strings.Fields(lines[2])[:5]; !reflect.DeepEqual(got, []string{"office-powershell", "-", "-", "-", "fail"}) {
		t.Errorf("%q", lines[2])
	}
	contains(t, lines[3], "Word launches PowerShell", "alert (1)", "pass")
	contains(t, lines[4], "An admin runs PowerShell from a terminal", "no alert", "0", "pass")
	contains(t, h.err.String(), "1 rules: 2 passed, 1 failed")
}

func TestTheRulesAndTestsFoldersAreTheDefault(t *testing.T) {
	folder := t.TempDir()
	kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	t.Chdir(folder)
	h := newHarness(t, kustofake.New(nil).Handler)
	out := h.ok("xdr", "detections", "test", "-o", "tsv", "--sort", "case", "--unique", "rule")
	if out != "office-powershell\tAn admin runs PowerShell from a terminal\tno alert\t0\tpass\t\n" {
		t.Errorf("%q", out)
	}
}

// The Python's Path options refuse a tests folder that is a file, and a tables file that
// is a folder, before the command runs; a tables file that is not there is the command's
// own to report.
func TestATestsFolderThatIsAFileIsAUsageError(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	kusto := kustofake.New(nil)
	h := newHarness(t, kusto.Handler)
	file := filepath.Join(tests, "endpoint", "office-powershell.yaml")
	contains(t, usageError(h.fails(ExitUsage, testArgs(rules, file)...)), "invalid value for --tests: dir "+util.PythonRepr(file)+" is a file.")
	contains(t, usageError(h.fails(ExitUsage, testArgs(rules, tests, "--tables", rules)...)),
		"invalid value for --tables: file "+util.PythonRepr(rules)+" is a directory.")
	contains(t, usageError(h.fails(ExitUsage, testArgs(rules, tests, "-o", "xml")...)), `"xml" is not one of`)
	contains(t, usageError(h.fails(ExitUsage, "xdr", "hunts", "test", rules, "--tests", file)), "dir "+util.PythonRepr(file)+" is a file.")
	if len(kusto.Commands) != 0 {
		t.Errorf("%v", kusto.Commands)
	}
	missing := filepath.Join(folder, "missing.json")
	message, _ := problem(h.fails(ExitError, testArgs(rules, tests, "--tables", missing)...))
	contains(t, message, missing)
}

func TestAPathThatCannotBeReadIsAUsageError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	locked := documentFile(t, folder, "locked.yaml", "exclusions: []\n")
	if err := os.Chmod(locked, 0); err != nil {
		t.Skip(err)
	}
	if file, err := os.Open(locked); err == nil {
		_ = file.Close()
		t.Skip("a file's mode does not stop this user reading it (as on Windows)")
	}
	h := newHarness(t, kustofake.New(nil).Handler)
	for option, line := range map[string][]string{
		"[PATH]...":      {"xdr", "detections", "test", locked, "--tests", tests},
		"--exclusions":   testArgs(rules, tests, "--exclusions", locked),
		"--tables":       testArgs(rules, tests, "--tables", locked),
		"--action-types": {"xdr", "detections", "check", rules, "--action-types", locked},
	} {
		label := map[string]string{"--tables": "file"}[option]
		if label == "" {
			label = "path"
		}
		contains(t, usageError(h.fails(ExitUsage, line...)), "invalid value for "+option+": "+label+" "+util.PythonRepr(locked)+" is not readable.")
	}
}
