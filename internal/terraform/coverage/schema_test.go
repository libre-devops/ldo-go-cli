package coverage_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
	"github.com/libre-devops/ldo-go-cli/internal/terraform/coverage"
)

func TestASchemaGivesEveryProvidersResourceTypesButTerraformsOwn(t *testing.T) {
	found, err := coverage.ReadSchema(terraformfake.CoverageSchema(t), map[string]string{terraformfake.Pause: "0.4.0", "other": "9"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Resources) != 3 || found.Resources["example_bucket"].Provider != terraformfake.Example ||
		found.Resources["pause_sleep"].Provider != terraformfake.Pause || found.Resources["example_queue"].Block["attributes"] == nil {
		t.Errorf("%v", found.Resources)
	}
	if _, has := found.Resources["terraform_data"]; has {
		t.Error("terraform_data is Terraform's own")
	}
	if !maps.Equal(found.Versions, map[string]string{terraformfake.Example: "", terraformfake.Pause: "0.4.0"}) {
		t.Errorf("%v", found.Versions)
	}
}

func TestASchemaWithNoProvidersHasNoResourceTypes(t *testing.T) {
	for _, text := range []string{`{"format_version": "1.0"}`, `{"provider_schemas": {"a/b/c": {}}}`,
		`{"format_version": "1.0", "provider_schemas": null}`} {
		found, err := coverage.ReadSchema(text, nil)
		if err != nil || len(found.Resources) != 0 {
			t.Errorf("%s: %v %v", text, found, err)
		}
	}
}

func TestWhatIsNotAProviderSchemaIsRefused(t *testing.T) {
	for text, message := range map[string]string{"": "the provider schema is not JSON", "{": "the provider schema is not JSON",
		"[]": "the JSON is not a provider schema", `{"values": {}}`: "the JSON is not a provider schema", `"text"`: "the JSON is not a provider schema"} {
		_, err := coverage.ReadSchema(text, nil)
		if err == nil || err.Error() != message || !errs.Is(err, errs.Input) || !strings.Contains(errs.HintOf(err), "providers schema -json") {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestASchemaFileIsReadWithOrWithoutAByteOrderMark(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "schema.json")
	if err := os.WriteFile(path, []byte("\ufeff"+terraformfake.CoverageSchema(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	found, err := coverage.LoadSchema(path)
	if err != nil || len(found.Resources) != 3 || found.Versions[terraformfake.Example] != "" {
		t.Errorf("%v %v", found, err)
	}
}

func TestASchemaFileThatCannotBeUsedSaysWhichFile(t *testing.T) {
	folder := t.TempDir()
	missing := filepath.Join(folder, "nowhere.json")
	if _, err := coverage.LoadSchema(missing); err == nil || !strings.Contains(err.Error(), "cannot read "+missing) || errs.HintOf(err) == "" {
		t.Error(err)
	}
	other := filepath.Join(folder, "plan.json")
	if err := os.WriteFile(other, []byte(`{"values": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := coverage.LoadSchema(other)
	if err == nil || err.Error() != other+": the JSON is not a provider schema" || !strings.Contains(errs.HintOf(err), "providers schema -json") {
		t.Error(err)
	}
	binary := filepath.Join(folder, "schema.bin")
	if err := os.WriteFile(binary, []byte("{\xff}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := coverage.LoadSchema(binary); err == nil || !strings.Contains(err.Error(), "schema.bin is not UTF-8 text") {
		t.Error(err)
	}
}

func tool(tools *terraformfake.Tools) *process.Command {
	return &process.Command{Name: "terraform", Runner: tools, LookPath: tools.LookPath}
}

func TestTheSchemaOfAnInitialisedFolderComesFromTerraformWithTheLockedVersions(t *testing.T) {
	tools := terraformfake.New("terraform")
	found := terraformfake.CoverageCase(t, "a resource that sets everything, and leaves the deprecated out")
	folder := terraformfake.WriteCase(t, t.TempDir(), found, true)
	schema, err := coverage.DumpSchema(context.Background(), tool(tools), folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Resources) != 3 || !maps.Equal(schema.Versions, map[string]string{terraformfake.Example: "1.2.3", terraformfake.Pause: "0.4.0"}) {
		t.Errorf("%v %v", schema.Resources, schema.Versions)
	}
	calls := tools.Calls()
	want := []string{"/usr/bin/terraform", "-chdir=" + folder, "providers", "schema", "-json"}
	if len(calls) != 1 || strings.Join(calls[0], " ") != strings.Join(want, " ") {
		t.Errorf("%v", calls)
	}
}

func TestAFolderThatIsNotInitialisedIsNeverInitialisedFromHere(t *testing.T) {
	tools := terraformfake.New("terraform")
	found := terraformfake.CoverageCase(t, "a resource that sets everything, and leaves the deprecated out")
	folder := terraformfake.WriteCase(t, t.TempDir(), found, false)
	_, err := coverage.DumpSchema(context.Background(), tool(tools), folder)
	if err == nil || err.Error() != "terraform has no provider schema for "+folder+": Inconsistent dependency lock file" ||
		!errs.Is(err, errs.Command) || errs.HintOf(err) != "initialise it first (terraform init -backend=false), or give the schema as a file" {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
	for _, call := range tools.Calls() {
		if strings.Contains(strings.Join(call, " "), "init") {
			t.Errorf("ran %v", call)
		}
	}
}

// answering is a terraform that ends every run the same way.
type answering struct{ result process.Result }

func (a answering) Run(context.Context, process.Request) (process.Result, error) {
	return a.result, nil
}

func TestATerraformThatFailsWithoutSayingWhyOrAnswersSomethingElseIsAnError(t *testing.T) {
	quiet := &process.Command{Name: "tofu", Executable: "/usr/bin/tofu", Runner: answering{process.Result{ExitCode: 7, Stderr: "Error: \nnothing more\n"}}}
	_, err := coverage.DumpSchema(context.Background(), quiet, "module")
	if err == nil || err.Error() != "tofu has no provider schema for module: it ended with exit code 7" ||
		!strings.Contains(errs.HintOf(err), "tofu init -backend=false") {
		t.Error(err)
	}
	odd := &process.Command{Name: "terraform", Executable: "/usr/bin/terraform", Runner: answering{process.Result{Stdout: "[]"}}}
	_, err = coverage.DumpSchema(context.Background(), odd, "module")
	if err == nil || err.Error() != "terraform gave no provider schema for module: the JSON is not a provider schema" || !errs.Is(err, errs.Command) {
		t.Error(err)
	}
	if _, err := coverage.DumpSchema(context.Background(), tool(terraformfake.New()), "module"); err == nil || !strings.Contains(err.Error(), "not on PATH") {
		t.Error(err)
	}
}

func TestTheLockFileGivesEachProvidersVersion(t *testing.T) {
	folder := t.TempDir()
	if found := coverage.LockedVersions(folder); len(found) != 0 {
		t.Error(found)
	}
	lock := filepath.Join(folder, coverage.LockFile)
	text := terraformfake.Lock + "\nprovider {\n  version = \"1\"\n}\n\nprovider \"registry.terraform.io/hashicorp/none\" {\n}\n"
	if err := os.WriteFile(lock, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if found := coverage.LockedVersions(folder); !maps.Equal(found, map[string]string{terraformfake.Example: "1.2.3", terraformfake.Pause: "0.4.0"}) {
		t.Error(found)
	}
	for _, unreadable := range []string{"provider \"a\" {\n", "provider \"a\" {\n  version = \"\xff\"\n}\n"} {
		if err := os.WriteFile(lock, []byte(unreadable), 0o644); err != nil {
			t.Fatal(err)
		}
		if found := coverage.LockedVersions(folder); len(found) != 0 {
			t.Error(found)
		}
	}
}
