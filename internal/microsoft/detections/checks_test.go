package detections

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The rule cases in the shared detection-continuous.json, which LibreDevOpsHelpers'
// Test-LdoDetectionRule meets too.
func TestSharedContinuousRuleCases(t *testing.T) {
	held, _ := sharedcases.File(t, "detection-continuous").Get("rules")
	rules, _ := held.([]any)
	if len(rules) == 0 {
		t.Fatal("no rule cases")
	}
	for _, item := range rules {
		shared := specOf(t, jsontext.Dumps(item, 0))
		t.Run(sharedcases.Name(shared), func(t *testing.T) {
			found := CheckFile(written(t, "rule.yaml", sharedcases.Text(shared, "rule")), nil)
			if running, _ := shared.Get("continuous"); found.Continuous != running {
				t.Errorf("continuous %v, want %v", found.Continuous, running)
			}
			wanted, _ := shared.Get("notes")
			if got, want := sharedcases.Shape(noteRows(found.Notes)), sharedcases.Shape(wanted); got != want {
				t.Errorf("notes:\n got %s\nwant %s", got, want)
			}
		})
	}
}

func TestAFileThatCannotBeReadIsOneProblem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "binary.yaml")
	if err := os.WriteFile(path, []byte("\xff\xfe\x00bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	found := CheckFile(path, nil)
	if len(found.Notes) != 1 || found.Notes[0].Line != 1 || found.Notes[0].Column != 1 || found.Notes[0].Rule != RuleFileRule {
		t.Errorf("notes %v", found.Notes)
	}
	if found.Path != path || len(found.Spec) != 0 || found.Continuous {
		t.Errorf("found %+v", found)
	}
}

func TestAYAMLErrorWithoutAPlaceIsPlacedAtTheStart(t *testing.T) {
	want := jsontext.Note{Line: 1, Column: 1, Severity: "error", Rule: RuleFileRule, Message: "the input is empty"}
	if note := YAMLNote(nil); note != want {
		t.Errorf("note %+v", note)
	}
	if note := YAMLNote(yamlreader.Scan("").Err); note != want {
		t.Errorf("note %+v", note)
	}
}

func TestAFileThatIsNotYAMLIsOneProblemWhereReadingStopped(t *testing.T) {
	found := CheckFile(written(t, "rule.yaml", "display_name: A\nquery: [unclosed\n\tfrequency: PT0S\n"), ActionTypes{})
	if len(found.Notes) != 1 || found.Notes[0].Rule != RuleFileRule || found.Notes[0].Line == 1 && found.Notes[0].Column == 1 {
		t.Errorf("notes %v", found.Notes)
	}
	// The hint, when the reader has one, follows in brackets.
	tabbed := CheckFile(written(t, "rule.yaml", "a:\n\tb: 1\n"), nil)
	if len(tabbed.Notes) != 1 || !strings.HasSuffix(tabbed.Notes[0].Message, ")") || tabbed.Notes[0].Line != 2 {
		t.Errorf("notes %v", tabbed.Notes)
	}
}

const scheduledRule = `display_name: A
frequency: PT1H
query: |
  IdentityDirectoryEvents
  | where ActionType == "SID History changed"
`

func TestAScheduledRuleIsCheckedForActionTypesWhenListsAreGiven(t *testing.T) {
	path := written(t, "rule.yaml", scheduledRule)
	if found := CheckFile(path, nil); len(found.Notes) != 0 || len(found.Spec) != 3 {
		t.Errorf("found %+v", found)
	}
	found := CheckFile(path, sharedActionTypes(t))
	want := []jsontext.Note{{
		Line: 5, Column: 25, Severity: "error", Rule: "action-type",
		Message: `"SID History changed" is not an action type of IdentityDirectoryEvents, as ` +
			`Defender's schema lists them: did you mean "SID-History changed"?`,
	}}
	if found.Continuous || !reflect.DeepEqual(found.Notes, want) {
		t.Errorf("found %+v", found)
	}
}

func TestAContinuousRuleHasBothChecksInTheOrderTheyAreWritten(t *testing.T) {
	text := strings.Replace(scheduledRule, "PT1H", "PT0S", 1) + "  | summarize count() by AccountName\n"
	found := CheckFile(written(t, "rule.yaml", text), sharedActionTypes(t))
	placed := [][2]any{}
	for _, note := range found.Notes {
		placed = append(placed, [2]any{note.Line, note.Rule})
	}
	want := [][2]any{{5, "action-type"}, {6, "continuous-operator"}, {6, "continuous-function"}}
	if !found.Continuous || !reflect.DeepEqual(placed, want) {
		t.Errorf("notes %v", found.Notes)
	}
}

func TestAHuntWithNoFrequencyIsCheckedForActionTypes(t *testing.T) {
	text := "name: A\nquery: 'DeviceNetworkEvents | where ActionType == \"Nope\"'\n"
	found := CheckFile(written(t, "hunt.yaml", text), sharedActionTypes(t))
	if len(found.Notes) != 1 {
		t.Fatalf("notes %v", found.Notes)
	}
	note := found.Notes[0]
	if note.Line != 2 || note.Column != 8 || note.Rule != "action-type" || !strings.HasSuffix(note.Message, "(line 1, position 43 of the query)") {
		t.Errorf("note %+v", note)
	}
}

func TestAFileWithNoQueryHasNothingToCheckUnlessItRunsContinuously(t *testing.T) {
	listed := sharedActionTypes(t)
	if found := CheckFile(written(t, "rule.yaml", "display_name: A\nfrequency: PT1H\n"), listed); len(found.Notes) != 0 || found.Continuous {
		t.Errorf("found %+v", found)
	}
	for _, text := range []string{"display_name: A\nfrequency: PT0S\n", "frequency: ' pt0s '\nquery: '  '\n", "frequency: PT0S\nquery: [a]\n"} {
		found := CheckFile(written(t, "rule.yaml", text), listed)
		if len(found.Notes) != 1 || found.Notes[0].Rule != RuleQueryRule || !found.Continuous ||
			found.Notes[0].Message != "the rule runs continuously, and has no query to check" {
			t.Errorf("%q: %+v", text, found)
		}
	}
	// What is not a map holds no rule.
	if found := CheckFile(written(t, "rule.yaml", "- a list\n"), listed); len(found.Notes) != 0 || len(found.Spec) != 0 {
		t.Errorf("found %+v", found)
	}
}
