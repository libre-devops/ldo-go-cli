package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
)

// The twins of the Python's tests/cli/commands/copilot, but for apps
// (cmd_copilot_apps_test.go). Checking a package sends nothing, and the only engine is the
// fake emulator.

// lines is a command's output, a line at a time.
func lines(out string) []string { return strings.Split(strings.TrimSuffix(out, "\n"), "\n") }

func TestAPackageThatKeepsTheRulesExits0(t *testing.T) {
	folder := copilotfake.Package().Folder(t, filepath.Join(t.TempDir(), "app"))
	h := newHarness(t, nil)
	want := []string{"LEVEL,FILE,PATH,RULE,MESSAGE",
		"INFO," + filepath.Join(folder, "declarativeAgent.json") + ",$.capabilities,agent-licence,a user needs: none (Copilot Chat without a licence)"}
	if got := lines(h.ok("copilot", "validate", folder, "-o", "csv")); !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	contains(t, h.err.String(), "0 FAIL, 0 WARN, 1 INFO (without the store rules)")
}

func TestAPackageThatBreaksARuleExits3AndJSONGivesEachFinding(t *testing.T) {
	manifest := copilotfake.Replaced(t, copilotfake.Manifest("1.25"), `"manifestVersion": "1.25"`, `"manifestVersion": "1.18"`)
	path := copilotfake.Package().With(copilotfake.Files{"manifest.json": manifest, "notes.md": "x"}).Zip(t, filepath.Join(t.TempDir(), "app.zip"))
	h := newHarness(t, nil)
	if code := h.run("copilot", "validate", path, "--store", "-o", "json"); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	found := records(t, h.out.String())
	want := map[string]any{"level": "FAIL", "file": path + "!manifest.json", "path": "$.manifestVersion", "rule": "manifest-version",
		"message": "1.18 has no published schema, and copilotAgents needs 1.19 or later: use 1.31"}
	if !reflect.DeepEqual(found[0], want) || found[len(found)-1]["path"] != nil {
		t.Errorf("%v", found)
	}
	contains(t, h.err.String(), "(with the store rules)")
}

func TestATableShowsEachLevel(t *testing.T) {
	path := copilotfake.Package().With(copilotfake.Files{"notes.md": "x"}).Zip(t, filepath.Join(t.TempDir(), "app.zip"))
	h := newHarness(t, nil)
	contains(t, h.ok("copilot", "validate", path), "WARN", "package-layout", "INFO")
}

func TestAPathToValidateIsNeededAndMustBeThere(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "x.zip")
	h := newHarness(t, nil)
	message, hint := problem(h.fails(ExitError, "copilot", "validate", missing))
	if message != missing+" does not exist" || hint != "name agent folders, zips or files" {
		t.Errorf("%q, hint %q", message, hint)
	}
	h.fails(ExitUsage, "copilot", "validate")
	h.fails(ExitUsage, "copilot", "test")
}

// queryArgs is copilot test on the queries written, and more.
func queryArgs(paths kustofake.Queries, more ...string) []string {
	return append([]string{"copilot", "test", paths.Folder, "--tests", paths.Tests, "--tables", paths.Tables}, more...)
}

func TestEachQuerysCaseIsARowAndAllPassingExits0(t *testing.T) {
	paths := kustofake.WriteQueries(t, t.TempDir(), "")
	kusto := kustofake.New(kustofake.OpenIncidents)
	h := newHarness(t, kusto.Handler)
	want := []string{"QUERY,CASE,EXPECT,ROWS,RESULT,DETAIL",
		"open-incidents,Open incidents by severity,rows (1),1,pass,",
		"open-incidents,Closed incidents alone make an empty queue,no rows,0,pass,"}
	if got := lines(h.ok(queryArgs(paths, "-o", "csv")...)); !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	contains(t, h.err.String(), "1 queries: 2 passed, 0 failed")
	for _, query := range kusto.Queries {
		contains(t, query.Text, "ago(24h)")
	}
	created := ""
	for _, command := range kusto.Commands {
		if strings.HasPrefix(command.Text, ".create tables") {
			created += command.Text
		}
	}
	// A query that names only tables of its own runs on Defender's, with a workspace's.
	contains(t, created, "incidents (['IncidentId']:string, ['Severity']:string", "SigninLogs (", "DeviceInfo (")
}

func TestAWrongExpectationOfAQueryExits3(t *testing.T) {
	paths := kustofake.WriteQueries(t, t.TempDir(), copilotfake.Replaced(t, kustofake.QueryTests, "Open: 2}", "Open: 3}"))
	h := newHarness(t, kustofake.New(kustofake.OpenIncidents).Handler)
	if code := h.run(queryArgs(paths, "-o", "json")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	want := map[string]any{"query": "open-incidents", "case": "Open incidents by severity", "expect": "rows", "count": 1.0, "rows": 1.0,
		"passed": false, "detail": "no result row matches output[0] {Severity: High, Open: 3}; nearest: {Severity: High, Open: 2}"}
	if found := records(t, h.out.String()); !reflect.DeepEqual(found[0], want) {
		t.Errorf("%v", found)
	}
	contains(t, h.err.String(), "1 queries: 1 passed, 1 failed")
}

func TestAQuerysCaseAndTargetCanBeChosen(t *testing.T) {
	paths := kustofake.WriteQueries(t, t.TempDir(), "")
	kusto := kustofake.New(kustofake.OpenIncidents)
	h := newHarness(t, kusto.Handler)
	out := h.ok(queryArgs(paths, "--case", "Closed incidents alone make an empty queue", "--target", "none", "-o", "csv")...)
	if got := lines(out); len(got) != 2 {
		t.Errorf("%q", got)
	}
	for _, command := range kusto.Commands {
		if strings.Contains(command.Text, "DeviceInfo") {
			t.Errorf("Defender's tables were made: %s", command.Text)
		}
	}
	h = newHarness(t, kusto.Handler)
	message, hint := problem(h.fails(ExitError, queryArgs(paths, "--target", "splunk")...))
	if message != "--target splunk is not one of auto, defender, sentinel, none" || hint != "give defender, sentinel, none, or auto" {
		t.Errorf("%q, hint %q", message, hint)
	}
}

func TestWhatHoldsNoQueriesOrTestsIsRefused(t *testing.T) {
	folder := t.TempDir()
	paths := kustofake.WriteQueries(t, folder, "")
	empty := filepath.Join(folder, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	for want, args := range map[string][]string{
		"there are no queries to test":            {"copilot", "test", empty, "--tests", empty},
		"there is no tests folder " + empty + "x": {"copilot", "test", paths.Folder, "--tests", empty + "x"},
		empty + "x does not exist":                {"copilot", "test", empty + "x"},
		"none.json has no tables":                 {"copilot", "test", paths.Folder, "--tests", paths.Tests, "--tables", documentFile(t, folder, "none.json", "{}")},
	} {
		h := newHarness(t, kustofake.New(nil).Handler)
		contains(t, h.fails(ExitError, args...), want)
	}
	// The emulator is on this machine, or the run does not start.
	h := newHarness(t, kustofake.New(nil).Handler)
	contains(t, h.fails(ExitError, queryArgs(paths, "--engine", "https://example.com")...), "example.com")
	if len(h.transport.Seen()) > 0 {
		t.Error("a request was sent")
	}
}
