package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
)

// The twins of the Python's tests/cli/commands/xdr/test_hunts.py, on the fake emulator.

// huntArgs is xdr hunts test on hunts with its tests in tests, and more.
func huntArgs(hunts, tests string, more ...string) []string {
	return append([]string{"xdr", "hunts", "test", hunts, "--tests", tests}, more...)
}

func TestEachHuntsCaseIsARowAndAllPassingExits0(t *testing.T) {
	hunts, tests := kustofake.WriteHunts(t, t.TempDir(), kustofake.Hunt, kustofake.HuntTests)
	h := newHarness(t, kustofake.New(kustofake.RareParents).Handler)
	out := h.ok(huntArgs(hunts, tests, "-o", "csv")...)
	want := []string{
		"HUNT,CASE,EXPECT,ROWS,RESULT,DETAIL",
		"rare-parent-of-shell,A parent seen on one device,rows (1),1,pass,",
		"rare-parent-of-shell,Nothing starts a shell,no rows,0,pass,",
	}
	if got := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	contains(t, h.err.String(), "1 hunts: 2 passed, 0 failed")
}

func TestAFailingCaseExits3WithEachRecordNamedForItsHunt(t *testing.T) {
	hunts, tests := kustofake.WriteHunts(t, t.TempDir(), kustofake.Hunt, kustofake.HuntTests)
	kusto := kustofake.New(func(string, kustofake.Tables) httpfake.Reply {
		return kustofake.Result([]string{"InitiatingProcessFileName"}, [][]any{{"a"}, {"b"}})
	})
	h := newHarness(t, kusto.Handler)
	if code := h.run(huntArgs(hunts, tests, "-o", "json")...); code != ExitAttention {
		t.Fatalf("exit %d\n%s%s", code, h.out, h.err)
	}
	want := []map[string]any{
		{"hunt": "rare-parent-of-shell", "case": "A parent seen on one device", "expect": "rows", "count": 1.0, "rows": 2.0,
			"passed": false, "detail": "the query returned 2 rows, where the test expects 1; the result has no " +
				"Devices, which the case expects"},
		{"hunt": "rare-parent-of-shell", "case": "Nothing starts a shell", "expect": "no_rows", "count": nil, "rows": 2.0,
			"passed": false, "detail": "the query returned 2 rows, where the test expects none"},
	}
	if found := records(t, h.out.String()); !reflect.DeepEqual(found, want) {
		t.Errorf("%v", found)
	}
	contains(t, h.err.String(), "1 hunts: 0 passed, 2 failed")
}

func TestHuntsAndTestsAreFoundWhereTheyUsuallyAre(t *testing.T) {
	folder := t.TempDir()
	kustofake.WriteHunts(t, folder, kustofake.Hunt, kustofake.HuntTests)
	t.Chdir(folder)
	h := newHarness(t, kustofake.New(kustofake.RareParents).Handler)
	var cases []string
	for _, line := range strings.Split(strings.TrimSuffix(h.ok("xdr", "hunts", "test", "-o", "tsv"), "\n"), "\n") {
		cases = append(cases, strings.Split(line, "\t")[1])
	}
	if !reflect.DeepEqual(cases, []string{"A parent seen on one device", "Nothing starts a shell"}) {
		t.Errorf("%q", cases)
	}
}

func TestAFolderWithNoHuntsIsRefused(t *testing.T) {
	folder := t.TempDir()
	_, tests := kustofake.WriteHunts(t, folder, kustofake.Hunt, kustofake.HuntTests)
	empty := filepath.Join(folder, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, kustofake.New(nil).Handler)
	message, hint := problem(h.fails(ExitError, huntArgs(empty, tests)...))
	if message != "there are no hunt files to test" || hint != "name hunt files or a folder" {
		t.Errorf("%q, hint %q", message, hint)
	}
}

func TestAnUnknownOptionOfHuntsTestIsAUsageError(t *testing.T) {
	h := newHarness(t, kustofake.New(nil).Handler)
	contains(t, usageError(h.fails(ExitUsage, "xdr", "hunts", "test", "--expect", "rows")), "--expect")
	// Exclusions are a detection rule's: a hunt is deployed nowhere.
	contains(t, usageError(h.fails(ExitUsage, "xdr", "hunts", "test", "--exclusions", "x")), "--exclusions")
}

// The options the two test commands share work for a hunt as for a rule (no twin in the
// Python's tests: looked at in the Python itself).
func TestAHuntsCaseTablesAndEngineCanBeNamed(t *testing.T) {
	folder := t.TempDir()
	hunts, tests := kustofake.WriteHunts(t, folder, kustofake.Hunt, kustofake.HuntTests)
	tables := documentFile(t, folder, "tables.json", `{"tables": {"MyTable": {"Timestamp": "datetime"}}}`)
	kusto := kustofake.New(kustofake.RareParents)
	h := newHarness(t, kusto.Handler)
	out := h.ok(huntArgs(hunts, tests, "--case", "Nothing starts a shell", "--tables", tables, "--engine", "http://127.0.0.1:18080")...)
	contains(t, out, "HUNT", "Nothing starts a shell", "no rows", "pass")
	if strings.Contains(out, "A parent seen on one device") {
		t.Errorf("%q", out)
	}
	if first := h.transport.Seen()[0].URL.String(); first != "http://127.0.0.1:18080/v1/rest/mgmt" {
		t.Errorf("%q", first)
	}
	var created bool
	for _, command := range kusto.Commands {
		created = created || strings.Contains(command.Text, "MyTable (['Timestamp']:datetime)")
	}
	if !created {
		t.Errorf("MyTable was not made: %v", kusto.Commands)
	}
	contains(t, h.err.String(), "1 hunts: 1 passed, 0 failed")
}
