package coverage_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/terraform/coverage"
)

func written(t *testing.T, text string) string {
	t.Helper()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, coverage.File), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestAFolderWithoutTheFileOrWithOneThatListsNothingExcludesNothing(t *testing.T) {
	if found, err := coverage.ReadExclusions(t.TempDir()); err != nil || len(found) != 0 {
		t.Error(found, err)
	}
	for _, text := range []string{"", "# Nothing yet.\n", "exclusions: []\n", "exclusions:\n", "other: 1\n", "- a\n",
		"exclusions: ''\n", "exclusions: false\n", "exclusions: 0\n", "exclusions: 0.0\n", "exclusions: {}\n"} {
		if found, err := coverage.ReadExclusions(written(t, text)); err != nil || len(found) != 0 {
			t.Errorf("%q: %v %v", text, found, err)
		}
	}
}

func TestEachPathComesWithItsReasonAndTheLastOfTwoIsKept(t *testing.T) {
	text := "\ufeff# Gaps left on purpose.\nexclusions:\n  - path: example_bucket.region\n    reason: The provider's own.\n" +
		"  - reason: >-\n      Rules are their own module,\n      used beside this one.\n    path: example_bucket.rule\n    owner: platform\n" +
		"  - {path: a.b, reason: first}\n  - {path: a.b, reason: second}\n"
	found, err := coverage.ReadExclusions(written(t, text))
	want := map[string]string{"example_bucket.region": "The provider's own.",
		"example_bucket.rule": "Rules are their own module, used beside this one.", "a.b": "second"}
	if err != nil || !maps.Equal(found, want) {
		t.Error(found, err)
	}
}

func TestAnEntryNeedsAPathAndAReason(t *testing.T) {
	for _, entry := range []string{"path: a.b", "reason: why", "{path: a.b, reason: ''}", "{path: '', reason: why}",
		"{path: 12, reason: why}", "{path: a.b, reason: [why]}", "a.b", "[a.b, why]"} {
		folder := written(t, "exclusions:\n  - "+entry+"\n")
		_, err := coverage.ReadExclusions(folder)
		if err == nil || !strings.Contains(err.Error(), "every exclusion needs a path and a reason") ||
			!strings.HasPrefix(err.Error(), filepath.Join(folder, coverage.File)) || !strings.Contains(errs.HintOf(err), "a path") {
			t.Errorf("%q: %v", entry, err)
		}
	}
}

func TestExclusionsHaveToBeAListOfYAML(t *testing.T) {
	if _, err := coverage.ReadExclusions(written(t, "exclusions: none\n")); err == nil || !strings.Contains(err.Error(), "exclusions is not a list") {
		t.Error(err)
	}
	_, err := coverage.ReadExclusions(written(t, "exclusions:\n  - path: [a.b\n"))
	if err == nil || !strings.Contains(err.Error(), "not YAML") || !strings.Contains(err.Error(), "line 2") || errs.HintOf(err) == "" {
		t.Error(err)
	}
}

func TestAFileThatIsNotTextOrNotAFileCannotBeRead(t *testing.T) {
	if _, err := coverage.ReadExclusions(written(t, "exclusions: \xff\n")); err == nil || !strings.Contains(err.Error(), "cannot read") {
		t.Error(err)
	}
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, coverage.File), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := coverage.ReadExclusions(folder); err == nil || !strings.Contains(err.Error(), "cannot read") {
		t.Error(err)
	}
}
