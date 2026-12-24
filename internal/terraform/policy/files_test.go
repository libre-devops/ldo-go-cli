package policy

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
)

// pinned is a policy, and noMocks a test file for modules.policy.hcl with nothing in it.
var (
	pinned  = terraformfake.Policy{}.Text()
	noMocks = terraformfake.Tests()
)

// here makes a new folder with files in it the current one, so that paths are as someone
// types them.
func here(t *testing.T, files map[string]string) string {
	t.Helper()
	folder := t.TempDir()
	t.Chdir(folder)
	return terraformfake.WritePolicies(t, folder, files)
}

func found(t *testing.T, root, tests string) *Tree {
	t.Helper()
	tree, err := Find(root, tests)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// lines are texts a line each, with every path as Linux writes it.
func lines(texts ...string) string { return filepath.ToSlash(strings.Join(texts, "\n")) }

func paths(sources []*Source) string {
	named := make([]string, len(sources))
	for index, source := range sources {
		named[index] = source.Path
	}
	return strings.Join(named, " ")
}

// held is each folder of a tree, with its policies and its tests.
func held(tree *Tree) string {
	folders := make([]string, len(tree.Folders))
	for index, folder := range tree.Folders {
		folders[index] = folder.Path + ": " + paths(folder.Policies) + " | " + paths(folder.Tests)
	}
	return lines(folders...)
}

// same fails unless what is got is what is wanted.
func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%v\nwant\n%v", got, want)
	}
}

// links makes each link, by its path below the current folder, to where it leads.
func links(t *testing.T, made map[string]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("making links needs privileges on Windows")
	}
	for link, to := range made {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTestsBesideThePoliciesFolderAreFoundByThemselves(t *testing.T) {
	here(t, nil)
	tree := found(t, Policies, "")
	same(t, tree.Root+" "+tree.TestsRoot, "policies tests")
	same(t, held(tree), "policies: policies/modules.policy.hcl | tests/modules.policytest.hcl")
	if tree.Sources[0].IsTest() || !tree.Sources[1].IsTest() || len(tree.Strays) != 0 {
		t.Error(paths(tree.Sources), paths(tree.Strays))
	}
}

func TestTestsAreInThePoliciesOwnFolderWhenThereAreNoneBesideIt(t *testing.T) {
	here(t, map[string]string{
		"policies/a.policy.hcl":     pinned,
		"policies/a.policytest.hcl": noMocks,
		"tests/default.tftest.hcl":  "",
	})
	tree := found(t, Policies, "")
	same(t, tree.TestsRoot, "policies")
	same(t, held(tree), "policies: policies/a.policy.hcl | policies/a.policytest.hcl")
}

func TestTheFolderTestsIsBesideTheOneNamedWhereverThatIs(t *testing.T) {
	folder := here(t, nil)
	same(t, found(t, filepath.Join(folder, "policies"), "").TestsRoot, filepath.Join(folder, "tests"))
	t.Chdir(filepath.Join(folder, "policies"))
	tree := found(t, ".", "")
	same(t, tree.TestsRoot, filepath.Join("..", "tests"))
	same(t, held(tree), ".: modules.policy.hcl | ../tests/modules.policytest.hcl")
}

func TestEachFolderOfPoliciesGoesWithTheTestsInTheSamePlace(t *testing.T) {
	here(t, map[string]string{
		"policies/b.policy.hcl":           pinned,
		"policies/a.policy.hcl":           pinned,
		"policies/deep/er/c.policy.hcl":   pinned,
		"policies/.hidden/d.policy.hcl":   "{",
		"checks/z.policytest.hcl":         noMocks,
		"checks/deep/er/c.policytest.hcl": noMocks,
		"checks/deep/lost.policytest.hcl": noMocks,
		"checks/.hidden/e.policytest.hcl": "{",
	})
	tree := found(t, "policies", "checks")
	same(t, held(tree), lines(
		"policies: policies/a.policy.hcl policies/b.policy.hcl | checks/z.policytest.hcl",
		"policies/deep/er: policies/deep/er/c.policy.hcl | checks/deep/er/c.policytest.hcl",
	))
	same(t, lines(paths(tree.Strays)), "checks/deep/lost.policytest.hcl")
}

func TestAFolderWithNoTestsHasNone(t *testing.T) {
	here(t, map[string]string{"policies/a.policy.hcl": pinned})
	folder := found(t, Policies, "").Folders[0]
	if folder.TestsPath != "policies" || len(folder.Tests) != 0 {
		t.Errorf("%+v", folder)
	}
}

func TestATestBesidePoliciesWhoseTestsAreKeptApartBelongsToNone(t *testing.T) {
	terraformfake.WritePolicies(t, here(t, nil), map[string]string{"policies/beside.policytest.hcl": noMocks})
	same(t, lines(paths(found(t, Policies, "").Strays)), "policies/beside.policytest.hcl")
}

func TestWhatTfpolicyReadsBesideTheHCLGoesWithItsFolder(t *testing.T) {
	terraformfake.WritePolicies(t, here(t, nil), map[string]string{
		"policies/more.policy.json":     "{}",
		"policies/README.md":            "",
		"policies/near.policies.hcl":    "",
		"tests/more.policytest.json":    "{}",
		"tests/more.tftest.hcl":         "",
		"tests/.hidden.policytest.json": "{}",
	})
	tree := found(t, Policies, "")
	same(t, lines(tree.Folders[0].Files...), lines(
		"policies/modules.policy.hcl", "policies/more.policy.json",
		"tests/.hidden.policytest.json", "tests/modules.policytest.hcl", "tests/more.policytest.json",
	))
	if !slices.Contains(tree.Files, filepath.Join("policies", "near.policies.hcl")) {
		t.Error(tree.Files)
	}
}

func TestANameIsNearlyRightInAnyCase(t *testing.T) {
	right := []string{"x.policy.hcl", "x.POLICIES.HCL", "x.tfpolicytest.hcl", "x.policy.test.hcl", "x.policy-\u00e9\u00b2.json",
		"x.policy.tf", "x.policy.tf.bak", "x.pol\u0131cy.hcl", "x.POL\u0130CY.HCL", "x.policy.test\u017f.hcl"}
	wrong := []string{"policy.hcl", "x.polcy.hcl", "x.policy hcl", "x.policy.tfvars", "x.policy.tf2", "x.policy.tf_", "x.policy.tf\u00e9"}
	for _, name := range slices.Concat(right, wrong) {
		if near.MatchString(name) != slices.Contains(right, name) {
			t.Errorf("%s: %t", name, near.MatchString(name))
		}
	}
}

func TestATestsFolderAmongThePoliciesIsReadOnce(t *testing.T) {
	folder := here(t, map[string]string{"p/a.policy.hcl": pinned, "p/tests/a.policytest.hcl": noMocks})
	for _, tests := range []string{filepath.Join("p", "tests"), filepath.Join(folder, "p", "tests")} {
		tree := found(t, "p", tests)
		same(t, lines(tree.Files...), lines("p/a.policy.hcl", "p/tests/a.policytest.hcl"))
		if len(tree.Folders[0].Tests) != 1 || len(tree.Strays) != 0 {
			t.Errorf("%s: %+v", tests, tree)
		}
	}
}

func TestAFileThatCannotBeReadSaysWhyAndTheRestAreRead(t *testing.T) {
	terraformfake.WritePolicies(t, here(t, nil), map[string]string{
		"policies/open.policy.hcl":  "x = 1\ny = \"\n",
		"policies/latin.policy.hcl": "# one\n# caf\xe9\n",
	})
	for _, source := range found(t, Policies, "").Sources {
		said := "read"
		if source.Err != nil {
			said = source.Err.Error()
		}
		want := map[string]string{
			"open.policy.hcl": "line 2: a string is not closed", "latin.policy.hcl": "line 2: this is not UTF-8 text",
			"modules.policy.hcl": "read", "modules.policytest.hcl": "read",
		}[filepath.Base(source.Path)]
		if said != want {
			t.Errorf("%s: %s, want %s", source.Path, said, want)
		}
		if named := source.Policies(); source.Err != nil && len(source.Body.Blocks) != 0 ||
			filepath.Base(source.Path) == "modules.policy.hcl" && (len(named) != 1 || named[0].Name() != "pinned") {
			t.Errorf("%s holds %v", source.Path, named)
		}
	}
}

func TestNoFolderAndNoPoliciesAreErrors(t *testing.T) {
	here(t, map[string]string{"empty/.git/a.policy.hcl": pinned, "empty/shut.policytest.hcl": "{", "file.policy.hcl": pinned})
	for _, test := range []struct{ root, tests, want string }{
		{"nowhere", "", "no such folder: nowhere"},
		{"file.policy.hcl", "", "not a folder: file.policy.hcl"},
		{"empty", "nowhere", "no such folder: nowhere"},
		{"empty", "file.policy.hcl", "not a folder: file.policy.hcl"},
		{"empty", "", "No policies (files ending .policy.hcl) in empty or its subfolders"},
	} {
		_, err := Find(test.root, test.tests)
		if !errs.Is(err, errs.Input) || err.Error() != test.want || errs.HintOf(err) == "" {
			t.Errorf("%s and %s: %v (%s)", test.root, test.tests, err, errs.HintOf(err))
		}
	}
}

func TestAFolderOrFileThatCannotBeOpenedIsAnErrorNotPassedOver(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that cannot be read")
	}
	terraformfake.WritePolicies(t, here(t, nil), map[string]string{
		"policies/shut/a.policy.hcl": pinned, "tests/shut/a.policytest.hcl": noMocks,
	})
	for path, want := range map[string]string{
		"policies/shut":                "cannot read policies/shut: Permission denied",
		"tests/shut":                   "cannot read tests/shut: Permission denied",
		"policies/shut/a.policy.hcl":   "cannot read policies/shut/a.policy.hcl: Permission denied",
		"tests/shut/a.policytest.hcl":  "cannot read tests/shut/a.policytest.hcl: Permission denied",
		"tests/modules.policytest.hcl": "cannot read tests/modules.policytest.hcl: Permission denied",
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(path, 0)
		if _, err := Find(Policies, ""); !errs.Is(err, errs.Input) || err.Error() != want {
			t.Errorf("%v, want %s", err, want)
		}
		_ = os.Chmod(path, info.Mode())
	}
}

// linked is a folder with links in those of the policies and the tests: to a folder elsewhere
// that has some of each, to one beside them, back to one they are in, to a file and to
// nothing.
func linked(t *testing.T) {
	t.Helper()
	folder := here(t, map[string]string{
		"policies/ours/a.policy.hcl":         pinned,
		"policies/.terraform/x":              "",
		"tests/ours/a.policytest.hcl":        noMocks,
		"shared/policies/modules.policy.hcl": pinned,
	})
	terraformfake.WritePolicies(t, filepath.Join(folder, "shared"), nil)
	links(t, map[string]string{
		"policies/.terraform/cache":  "../../shared",
		"policies/.shared":           "../shared",
		"policies/common":            "../shared/policies",
		"policies/nothing":           "nothing",
		"policies/ours/b.policy.hcl": "a.policy.hcl",
		"policies/ours/up":           "..",
		"tests/common":               "../shared/tests",
		"tests/again":                "ours",
	})
}

func TestALinkedFolderIsNotFollowedButALinkedFileIsRead(t *testing.T) {
	linked(t)
	tree := found(t, Policies, "")
	same(t, held(tree), "policies/ours: policies/ours/a.policy.hcl policies/ours/b.policy.hcl | tests/ours/a.policytest.hcl")
	same(t, tree.Links, []string{"policies/common", "policies/ours/up", "tests/again", "tests/common"})
	same(t, len(tree.Strays), 0)
}

func TestALinkedFolderIsReadWhenItIsTheOneNamed(t *testing.T) {
	linked(t)
	tree := found(t, "policies/common", "tests/common")
	same(t, held(tree), "policies/common: policies/common/modules.policy.hcl | tests/common/modules.policytest.hcl")
	same(t, len(tree.Links)+len(tree.Strays), 0)
}

func TestPoliciesOnlyALinkLeadsToAreNotFoundAndTheHintSaysWhy(t *testing.T) {
	linked(t)
	_ = os.Mkdir("empty", 0o755)
	links(t, map[string]string{"empty/common": "../shared/policies"})
	_, err := Find("empty", "")
	if err == nil || !strings.HasPrefix(err.Error(), "No policies") || !strings.Contains(errs.HintOf(err), "linked folders are passed over") {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
}

func TestTestsOnlyALinkLeadsToNeverRun(t *testing.T) {
	linked(t)
	terraformfake.WritePolicies(t, ".", map[string]string{"policies/net/a.policy.hcl": pinned, "tests/x/a.policytest.hcl": noMocks})
	links(t, map[string]string{"tests/net": "x"})
	tree := found(t, Policies, "")
	same(t, strings.Split(held(tree), "\n")[0], "policies/net: policies/net/a.policy.hcl | ")
	same(t, paths(tree.Strays), "tests/x/a.policytest.hcl")
}

func TestALinkAmongTestsInsideThePoliciesIsNamedOnce(t *testing.T) {
	linked(t)
	_ = os.Mkdir("policies/ours/checks", 0o755)
	links(t, map[string]string{"policies/ours/checks/shared": "../../../shared"})
	checks, _ := filepath.Abs("policies/ours/checks")
	same(t, found(t, "policies/ours", checks).Links, []string{"policies/ours/up", "policies/ours/checks/shared"})
}

func TestTestsALinkLeadsToAmongThePoliciesAreReadOnce(t *testing.T) {
	here(t, map[string]string{"policies/a.policy.hcl": pinned, "policies/checks/a.policytest.hcl": noMocks})
	links(t, map[string]string{"tests": "policies/checks"})
	tree := found(t, Policies, "")
	same(t, held(tree), "policies: policies/a.policy.hcl | tests/a.policytest.hcl")
	same(t, tree.Files, []string{"policies/a.policy.hcl", "policies/checks/a.policytest.hcl"})
	same(t, len(tree.Strays), 0)
	same(t, tree.policiesFor(tree.Files[1]), "policies")
}

func TestTargetsStartFromTheFolderOfThePolicies(t *testing.T) {
	here(t, map[string]string{"p/deep/a.policy.hcl": pinned, "t/deep/a.policytest.hcl": noMocks})
	tree := found(t, "p", "t")
	for test, want := range map[string]string{
		"t/deep/a.policytest.hcl": "p/deep", "t/a.policytest.hcl": "p", "p/deep/a.policytest.hcl": "p/deep",
	} {
		same(t, lines(tree.policiesFor(filepath.FromSlash(test))), want)
	}
}

func TestAFolderThatHasGoneIsKnownByItsPath(t *testing.T) {
	folder := here(t, nil)
	want := filepath.Join(folder, "gone")
	if resolvedFolder, err := filepath.EvalSymlinks(folder); err == nil && resolved("gone") != want && resolved("gone") != filepath.Join(resolvedFolder, "gone") {
		t.Errorf("%s, want %s", resolved("gone"), want)
	}
}
