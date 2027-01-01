package coverage_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
	"github.com/libre-devops/ldo-go-cli/internal/terraform/coverage"
)

// The shared cases of the coverage check, met here as the Python ldo meets them. Each case
// that is not an error is what schema_coverage.py, the script every module carried, finds:
// see the Python repository's tests/terraform/coverage/test_checks.py.

func schema(t *testing.T) *coverage.Schema {
	t.Helper()
	found, err := coverage.ReadSchema(terraformfake.CoverageSchema(t), map[string]string{terraformfake.Example: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// shape is a report as the cases write it.
func shape(t *testing.T, report *coverage.Report, folder string) yamltext.Ordered {
	t.Helper()
	problems := []any{}
	for _, problem := range report.Problems {
		file, err := filepath.Rel(folder, problem.File)
		if err != nil {
			t.Fatal(err)
		}
		var line any
		if problem.Line > 0 {
			line = problem.Line
		}
		problems = append(problems, yamltext.Ordered{
			{Key: "file", Value: filepath.ToSlash(file)}, {Key: "line", Value: line},
			{Key: "resource", Value: orNull(problem.Resource)}, {Key: "kind", Value: problem.Kind},
			{Key: "path", Value: problem.Path}, {Key: "provider", Value: orNull(problem.Provider)},
			{Key: "message", Value: problem.Message},
		})
	}
	providers, warnings := []any{}, []any{}
	for _, provider := range report.Providers {
		providers = append(providers, provider.Address)
	}
	for _, warning := range report.Warnings {
		warnings = append(warnings, warning)
	}
	return yamltext.Ordered{
		{Key: "problems", Value: problems}, {Key: "checked", Value: report.Checked},
		{Key: "excluded", Value: report.Excluded}, {Key: "left_out", Value: report.LeftOut},
		{Key: "providers", Value: providers}, {Key: "warnings", Value: warnings}, {Key: "summary", Value: report.Summary()},
	}
}

func TestAModuleIsHeldAgainstTheSchemaAsTheSharedCasesSay(t *testing.T) {
	held := schema(t)
	kinds := map[string]bool{}
	for _, found := range sharedcases.Cases(t, "terraform-coverage") {
		t.Run(sharedcases.Name(found), func(t *testing.T) {
			folder := terraformfake.WriteCase(t, t.TempDir(), found, false)
			report, err := coverage.Check(folder, held)
			if found.Has("error") {
				if err == nil {
					t.Fatalf("no error, but %+v", report)
				}
				said := strings.ReplaceAll(strings.ReplaceAll(err.Error(), folder+string(os.PathSeparator), ""), folder, ".")
				if said != sharedcases.Text(found, "error") || errs.HintOf(err) == "" {
					t.Errorf("%q (hint %q), not %q", said, errs.HintOf(err), sharedcases.Text(found, "error"))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := shape(t, report, folder)
			var want yamltext.Ordered
			for _, pair := range got {
				expected, _ := found.Get(pair.Key)
				want = append(want, yamltext.Pair{Key: pair.Key, Value: expected})
			}
			if sharedcases.Shape(got) != sharedcases.Shape(want) {
				t.Errorf("\n got %s\nwant %s", sharedcases.Shape(got), sharedcases.Shape(want))
			}
			for _, problem := range report.Problems {
				kinds[problem.Kind] = true
			}
		})
	}
	if len(kinds) != 5 {
		t.Errorf("the cases cover %v, not every kind of problem", kinds)
	}
}

func TestAProblemNamesTheFileTheLineAndTheResource(t *testing.T) {
	found := terraformfake.CoverageCase(t, "arguments and blocks never set, and no timeouts")
	folder := terraformfake.WriteCase(t, t.TempDir(), found, false)
	report, err := coverage.Check(folder, schema(t))
	if err != nil {
		t.Fatal(err)
	}
	want := coverage.Problem{File: filepath.Join(folder, "main.tf"), Line: 1, Resource: "example_bucket.this", Kind: coverage.Missing,
		Path: "region", Provider: terraformfake.Example,
		Message: "the provider has it and the module never sets it: expose it, or list it in .schema-coverage.yaml with the reason"}
	if report.Problems[0] != want {
		t.Errorf("%+v", report.Problems[0])
	}
}

func TestAStaleExclusionIsAProblemOfTheExclusionsFile(t *testing.T) {
	found := terraformfake.CoverageCase(t, "an exclusion that hides nothing says why")
	folder := terraformfake.WriteCase(t, t.TempDir(), found, false)
	report, err := coverage.Check(folder, schema(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range report.Problems {
		if problem.Kind != coverage.Stale || problem.File != filepath.Join(folder, coverage.File) || problem.Line != 0 ||
			problem.Resource != "" || problem.Provider != "" {
			t.Errorf("%+v", problem)
		}
	}
}

func TestTheProvidersOfTheResourcesCheckedComeWithTheVersionsKnown(t *testing.T) {
	found := terraformfake.CoverageCase(t, "a second provider's resources are checked, and Terraform's own is not")
	report, err := coverage.Check(terraformfake.WriteCase(t, t.TempDir(), found, false), schema(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Providers) != 2 || report.Providers[0] != (coverage.Provider{Address: terraformfake.Example, Version: "1.2.3"}) ||
		report.Providers[1] != (coverage.Provider{Address: terraformfake.Pause}) {
		t.Errorf("%+v", report.Providers)
	}
	if report.VersionOf(terraformfake.Example) != "1.2.3" || report.VersionOf(terraformfake.Pause) != "" || report.VersionOf("other") != "" {
		t.Error("versions")
	}
}

func TestAFileThatIsNotTextCannotBeChecked(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "main.tf"), []byte("resource \"example_queue\" \"this\" {\n  name = \"\xff\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := coverage.Check(folder, schema(t)); err == nil || !strings.Contains(err.Error(), "cannot read "+filepath.Join(folder, "main.tf")) {
		t.Error(err)
	}
}

func TestAFolderNamedLikeATerraformFileAndABlockWithoutItsLabelsArePassedOver(t *testing.T) {
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, "odd.tf"), 0o755); err != nil {
		t.Fatal(err)
	}
	text := "resource \"example_queue\" {\n}\n\nresource \"example_queue\" \"this\" {\n  name = \"a\"\n}\n"
	if err := os.WriteFile(filepath.Join(folder, "main.tf"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := coverage.Check(folder, schema(t))
	if err != nil || report.Checked != 1 || len(report.Problems) != 1 || report.Problems[0].Line != 4 {
		t.Errorf("%+v %v", report, err)
	}
}

func TestAFolderThatIsNotThereHasNoTerraformFiles(t *testing.T) {
	_, err := coverage.Check(filepath.Join(t.TempDir(), "nowhere"), schema(t))
	if err == nil || !strings.HasSuffix(err.Error(), "nowhere has no .tf files") || !errs.Is(err, errs.Input) {
		t.Error(err)
	}
}
