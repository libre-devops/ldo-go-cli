package policy

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
)

// texts are the strings a case holds under key.
func texts(found yamltext.Ordered, key string) []string {
	held, _ := found.Get(key)
	items, _ := held.([]any)
	var listed []string
	for _, item := range items {
		listed = append(listed, item.(string))
	}
	return listed
}

// linting is what Lint finds in a case's files, put in a new folder that is made the current
// one, so that the paths are as the case gives them.
func linting(t *testing.T, found yamltext.Ordered) (Report, error) {
	t.Helper()
	files := map[string]string{}
	held, _ := found.Get("files")
	for _, pair := range held.(yamltext.Ordered) {
		files[pair.Key] = pair.Value.(string)
	}
	here(t, files)
	policies, tests := sharedcases.Text(found, "policies"), sharedcases.Text(found, "tests")
	if tests == "" {
		tests = policies
	}
	tree, err := Find(policies, tests)
	if err != nil {
		return Report{}, err
	}
	return Lint(tree, texts(found, "exclude"))
}

func TestWhatTheStandardFinds(t *testing.T) {
	broken := map[string]bool{}
	for _, found := range sharedcases.Cases(t, "tfpolicy-lint") {
		t.Run(sharedcases.Name(found), func(t *testing.T) {
			report, err := linting(t, found)
			if refused := sharedcases.Text(found, "error"); refused != "" {
				if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), refused) {
					t.Errorf("%v, want %q", err, refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			written := []any{}
			for _, finding := range report.Findings {
				broken[finding.Rule] = true
				line := any(nil)
				if finding.Line != 0 {
					line = finding.Line
				}
				written = append(written, yamltext.Ordered{{Key: "file", Value: filepath.ToSlash(finding.Path)},
					{Key: "line", Value: line}, {Key: "rule", Value: finding.Rule}, {Key: "message", Value: finding.Message}})
				if finding.Check != "lint" {
					t.Errorf("found by %s", finding.Check)
				}
			}
			want, _ := found.Get("findings")
			if sharedcases.Shape(written) != sharedcases.Shape(want) {
				t.Errorf("got  %v\nwant %v", written, want)
			}
			if len(report.Said) != 0 {
				t.Error(report.Said)
			}
		})
	}
	if t.Failed() {
		return
	}
	for _, rule := range Rules {
		if !broken[rule.Name] {
			t.Errorf("no case breaks %s", rule.Name)
		}
	}
}

func rules(report Report) string {
	found := []string{}
	for _, finding := range report.Findings {
		found = append(found, filepath.ToSlash(finding.Place())+" "+finding.Rule)
	}
	return strings.Join(found, "\n")
}

func lintOf(t *testing.T, tree *Tree, exclude ...string) Report {
	t.Helper()
	report, err := Lint(tree, exclude)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestARuleThereIsNotIsRefusedWithTheNamesOfThoseThereAre(t *testing.T) {
	here(t, nil)
	_, err := Lint(found(t, Policies, ""), []string{"enforce_missing", "no_such", "nor_this"})
	if !errs.Is(err, errs.Input) || !strings.HasPrefix(err.Error(), "Unknown rule: no_such, nor_this. The rules are ") {
		t.Fatal(err)
	}
	every := []string{}
	for _, rule := range Rules {
		if every = append(every, rule.Name); !strings.Contains(err.Error(), rule.Name) {
			t.Errorf("%s is not named", rule.Name)
		}
	}
	if err := RequireRules(every); err != nil {
		t.Error(err)
	}
}

func TestAFileThatIsNotTextIsAFindingWithItsLineAndTheRestAreRead(t *testing.T) {
	terraformfake.WritePolicies(t, here(t, nil), map[string]string{
		"policies/z.policy.hcl":     terraformfake.Policy{Name: "Wrong"}.Text(),
		"policies/latin.policy.hcl": "# one\n# caf\xe9\n",
	})
	tree := found(t, Policies, "")
	same(t, rules(lintOf(t, tree)), "policies/latin.policy.hcl:2 file_unreadable\npolicies/z.policy.hcl:1 name_not_snake_case")
	same(t, rules(lintOf(t, tree, "file_unreadable", "name_not_snake_case")), "")
}

func TestAFindingGivesThePlaceAsThePathGivenLeadsToIt(t *testing.T) {
	folder := here(t, map[string]string{
		"p/a.policy.hcl": terraformfake.Policy{Name: "Wrong"}.Text(), "p/b.policies.hcl": "", "p/a.policytest.hcl": "",
	})
	same(t, rules(lintOf(t, found(t, "p", ""))),
		"p/a.policy.hcl:1 name_not_snake_case\np/a.policytest.hcl:1 targets_missing\np/b.policies.hcl file_not_read")
	same(t, lintOf(t, found(t, filepath.Join(folder, "p"), "")).Findings[0].Path, filepath.Join(folder, "p", "a.policy.hcl"))
}

func TestEachLinkedFolderIsAWarningAndNoFinding(t *testing.T) {
	here(t, nil)
	tree := found(t, Policies, "")
	tree.Links = []string{"policies/common", "tests/common"}
	same(t, lintOf(t, tree), Report{Warnings: []string{
		"policies/common is a link, which is not followed, so nothing in it is checked.",
		"tests/common is a link, which is not followed, so nothing in it is checked.",
	}})
}

func TestATargetNoFileCouldHaveIsOnlyUnknown(t *testing.T) {
	here(t, map[string]string{
		"p/a.policy.hcl": pinned,
		// No system has a folder with a null in its name.
		"p/a.policytest.hcl": terraformfake.TestsOf("\"nul\x00/a.policy.hcl\""),
	})
	same(t, rules(lintOf(t, found(t, "p", ""))), "p/a.policytest.hcl:2 target_unknown")
}

func TestATargetCanBeAWholePath(t *testing.T) {
	folder := here(t, map[string]string{"p/a.policy.hcl": pinned})
	whole := filepath.ToSlash(filepath.Join(folder, "p", "a.policy.hcl"))
	terraformfake.WritePolicies(t, folder, map[string]string{"p/a.policytest.hcl": terraformfake.TestsOf(`"` + whole + `"`)})
	same(t, rules(lintOf(t, found(t, "p", ""))), "")
}
