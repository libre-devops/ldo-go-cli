package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
)

// The shared coverage cases the command is tried with.
const (
	coverageWhole       = "a resource that sets everything, and leaves the deprecated out"
	coverageGaps        = "arguments and blocks never set, and no timeouts"
	coverageStale       = "only what is missing can be excluded"
	coverageUnknownType = "a resource type the schema lacks is not checked, and a warning says so"
	coverageSummary     = "schema coverage: 1 resource blocks checked, %d problems, 0 documented exclusions, %s"
)

// coverageHarness is a harness with tools on its PATH, and the module of a shared coverage
// case in a folder of its own.
func coverageHarness(t *testing.T, tools *terraformfake.Tools, name string, initialised bool) (*harness, string) {
	t.Helper()
	h := newHarness(t, nil)
	h.rt.LookPath, h.rt.Runner = tools.LookPath, tools
	return h, coverageModule(t, "module", name, initialised)
}

func coverageModule(t *testing.T, folder, name string, initialised bool) string {
	t.Helper()
	return terraformfake.WriteCase(t, filepath.Join(t.TempDir(), folder), terraformfake.CoverageCase(t, name), initialised)
}

func coverageSchemaFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "schema.json")
	if err := os.WriteFile(path, []byte(terraformfake.CoverageSchema(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTerraformCoverageHoldsTheCurrentFolderAgainstWhatTerraformSaysOfIt(t *testing.T) {
	tools := terraformfake.New("terraform")
	h, module := coverageHarness(t, tools, coverageGaps, true)
	t.Chdir(module)
	out := h.out
	stderr := h.fails(3, "terraform", "coverage", "-o", "json")
	if calls := tools.Calls(); len(calls) != 1 || strings.Join(calls[0], " ") != "/usr/bin/terraform -chdir=. providers schema -json" {
		t.Error(calls)
	}
	var rows []map[string]any
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, row := range rows {
		found = append(found, fmt.Sprint(row["kind"], " ", row["path"]))
	}
	want := []string{"missing region", "missing rule", "missing tags", "missing lifecycle_rule", "missing logging",
		"no_timeouts timeouts", "missing versioning"}
	if !reflect.DeepEqual(found, want) {
		t.Error(found)
	}
	first := map[string]any{"module": ".", "file": "main.tf", "line": 1.0, "resource": "example_bucket.this", "kind": "missing",
		"path": "region", "provider": terraformfake.Example, "provider_version": "1.2.3",
		"message": "the provider has it and the module never sets it: expose it, or list it in .schema-coverage.yaml with the reason"}
	if !reflect.DeepEqual(rows[0], first) {
		t.Error(rows[0])
	}
	contains(t, stderr, "held against "+terraformfake.Example+" 1.2.3", fmt.Sprintf(coverageSummary, 7, "2 deprecated arguments left out"))
}

func TestTerraformCoveragePassesAModuleWithNothingToPutRight(t *testing.T) {
	h, module := coverageHarness(t, terraformfake.New("terraform"), coverageWhole, true)
	if out := h.ok("terraform", "coverage", module, "-o", "tsv"); out != "" {
		t.Errorf("%q", out)
	}
	contains(t, h.err.String(), fmt.Sprintf(coverageSummary, 0, "2 deprecated arguments left out"))
}

func TestTerraformCoverageNeedsNoToolWithASchemaFileAndKnowsNoVersions(t *testing.T) {
	tools := terraformfake.New()
	h, module := coverageHarness(t, tools, coverageStale, false)
	out := h.out
	stderr := h.fails(3, "terraform", "coverage", module, "--schema", coverageSchemaFile(t))
	if calls := tools.Calls(); len(calls) != 0 {
		t.Error(calls)
	}
	contains(t, stderr, "held against "+terraformfake.Example+" (version not known)")
	table := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if got := strings.Join(strings.Fields(table[0]), " "); got != "FILE RESOURCE KIND PATH WHAT TO DO" {
		t.Error(got)
	}
	code, entries := filepath.Join(module, "main.tf")+":1", filepath.Join(module, ".schema-coverage.yaml")
	want := [][]string{
		{code, "example_bucket.this", "deprecated", "acl"}, {code, "example_bucket.this", "unknown", "colour"},
		{code, "example_bucket.this", "no_timeouts", "timeouts"}, {entries, "-", "stale_exclusion", "example_bucket.acl"},
		{entries, "-", "stale_exclusion", "example_bucket.colour"}, {entries, "-", "stale_exclusion", "example_bucket.timeouts"},
	}
	var got [][]string
	for _, line := range table[2:] {
		got = append(got, strings.Fields(line)[:4])
	}
	if !reflect.DeepEqual(got, want) {
		t.Error(got)
	}
	contains(t, table[len(table)-1], "only what is missing can be, and this is no_timeouts: add one")
}

func TestTerraformCoverageGivesAnEntryOfTheExclusionsFileNoLineResourceOrProvider(t *testing.T) {
	h, module := coverageHarness(t, terraformfake.New("terraform"), coverageStale, true)
	out := h.out
	h.fails(3, "terraform", "coverage", module+string(os.PathSeparator), "-o", "json")
	var rows []map[string]any
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	last := rows[len(rows)-1]
	if last["file"] != filepath.Join(module, ".schema-coverage.yaml") || last["module"] != module {
		t.Error(last)
	}
	for _, key := range []string{"line", "resource", "provider", "provider_version"} {
		if value, has := last[key]; !has || value != nil {
			t.Errorf("%s is %v", key, value)
		}
	}
}

func TestTerraformCoverageHoldsSeveralFoldersEachAgainstItsOwnSchema(t *testing.T) {
	tools := terraformfake.New("terraform")
	h, one := coverageHarness(t, tools, coverageWhole, true)
	two := coverageModule(t, "two", coverageGaps, true)
	out := h.out
	stderr := h.fails(3, "terraform", "coverage", one, two, "-o", "csv")
	calls := tools.Calls()
	if len(calls) != 2 || calls[0][1] != "-chdir="+one || calls[1][1] != "-chdir="+two {
		t.Error(calls)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if lines[0] != "FILE,RESOURCE,KIND,PATH,WHAT TO DO" || len(lines) != 8 {
		t.Error(lines)
	}
	for _, line := range lines[1:] {
		if !strings.HasPrefix(line, filepath.Join(two, "main.tf")+":1,") {
			t.Error(line)
		}
	}
	contains(t, stderr, one+": "+fmt.Sprintf(coverageSummary, 0, "2 deprecated"), two+": "+fmt.Sprintf(coverageSummary, 7, "2 deprecated"),
		two+": held against "+terraformfake.Example+" 1.2.3")
}

func TestTerraformCoverageSortsItsRowsAndMakesThemUnique(t *testing.T) {
	h, module := coverageHarness(t, terraformfake.New("terraform"), coverageGaps, true)
	out := h.out
	h.fails(3, "terraform", "coverage", module, "--sort", "path", "--unique", "kind", "-o", "tsv")
	var got []string
	for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		got = append(got, strings.Join(strings.Split(line, "\t")[2:4], " "))
	}
	if !reflect.DeepEqual(got, []string{"missing lifecycle_rule", "no_timeouts timeouts"}) {
		t.Error(got)
	}
}

func TestTerraformCoverageWarnsOfAResourceTypeTheSchemaLacks(t *testing.T) {
	h, module := coverageHarness(t, terraformfake.New("terraform"), coverageUnknownType, true)
	contains(t, h.fails(3, "terraform", "coverage", module), "2 resource blocks of type other_thing not checked",
		"1 resource block of type another_thing not checked")
}

func TestTerraformCoverageAsksTofuWhenTerraformIsNotThere(t *testing.T) {
	tools := terraformfake.New("tofu")
	h, module := coverageHarness(t, tools, coverageWhole, true)
	h.ok("terraform", "coverage", module)
	if calls := tools.Calls(); len(calls) != 1 || strings.Join(calls[0], " ") != "/usr/bin/tofu -chdir="+module+" providers schema -json" {
		t.Error(calls)
	}
}

func TestTerraformCoverageNeverInitialisesAFolder(t *testing.T) {
	tools := terraformfake.New("terraform")
	h, module := coverageHarness(t, tools, coverageWhole, false)
	contains(t, h.fails(1, "terraform", "coverage", module), "terraform has no provider schema for "+module+
		": Inconsistent dependency lock file", "terraform init -backend=false")
	if !errs.Is(h.ended, errs.Command) || len(tools.Calls()) != 1 {
		t.Error(h.ended, tools.Calls())
	}
}

func TestTerraformCoverageNeedsTerraformOrTofuOrASchemaFileItCanRead(t *testing.T) {
	h, module := coverageHarness(t, terraformfake.New(), coverageWhole, false)
	contains(t, h.fails(1, "terraform", "coverage", module), "neither terraform nor tofu is on PATH")
	if !errs.Is(h.ended, errs.Command) {
		t.Error(h.ended)
	}
	contains(t, h.fails(1, "terraform", "coverage", module, "--schema", filepath.Join(module, "none.json")), "cannot read")
	if !errs.Is(h.ended, errs.Input) {
		t.Error(h.ended)
	}
	contains(t, h.fails(1, "terraform", "coverage", filepath.Join(module, "nowhere"), "--schema", coverageSchemaFile(t)), "has no .tf files")
	contains(t, usageError(h.fails(2, "terraform", "coverage", module, "-o", "xml")), "xml")
}
