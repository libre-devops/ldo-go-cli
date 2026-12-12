package detections

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// sharedActionTypes is the lists the shared detection-action-types.json holds.
func sharedActionTypes(t *testing.T) ActionTypes {
	t.Helper()
	held, _ := sharedcases.File(t, "detection-action-types").Get("action_types")
	listed, err := ParseActionTypes(held, "shared")
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

// written writes text to a file of that name in a folder of the test's own, and gives its
// path.
func written(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// documentOf is what YAML text holds: a test's value, written as the Python tests write a
// literal.
func documentOf(t *testing.T, text string) any {
	t.Helper()
	scanned := yamlreader.Scan(text)
	if scanned.Err != nil {
		t.Fatal(scanned.Err)
	}
	return scanned.Documents[0]
}

func specOf(t *testing.T, text string) yamltext.Ordered {
	t.Helper()
	spec, _ := documentOf(t, text).(yamltext.Ordered)
	return spec
}

// Every case in the shared detection-action-types.json, which the Python ldo and
// LibreDevOpsHelpers' Test-LdoDetectionRule meet too.
func TestSharedActionTypeCases(t *testing.T) {
	listed := sharedActionTypes(t)
	for _, shared := range sharedcases.Cases(t, "detection-action-types") {
		t.Run(sharedcases.Name(shared), func(t *testing.T) {
			wanted, _ := shared.Get("notes")
			found := noteRows(ActionTypeProblems(sharedcases.Text(shared, "query"), listed))
			if got, want := sharedcases.Shape(found), sharedcases.Shape(wanted); got != want {
				t.Errorf("notes:\n got %s\nwant %s", got, want)
			}
		})
	}
}

func TestTheTablesWithTheColumnAreTheSharedFiles(t *testing.T) {
	wanted, _ := sharedcases.File(t, "detection-action-types").Get("tables_with_action_type")
	if got, want := sharedcases.Shape(sorted(withActionType())), sharedcases.Shape(wanted); got != want {
		t.Errorf("tables:\n got %s\nwant %s", got, want)
	}
}

func TestFilesAreReadTogetherAsOneList(t *testing.T) {
	published := written(t, "ActionTypeSchema-latest.json", `[{"TableName": "DeviceEvents", "ActionTypes": ["AntivirusDetection"]}]`)
	extra := written(t, "more.yaml", "- tableName: DeviceEvents\n  actionTypes: [UsbDriveMounted, AntivirusDetection]\n"+
		"- TableName: IdentityLogonEvents\n  ActionTypes: [LogonFailed]\n")
	listed, err := ReadActionTypes([]string{published, extra})
	want := ActionTypes{
		"DeviceEvents":        {"AntivirusDetection", "UsbDriveMounted"},
		"IdentityLogonEvents": {"LogonFailed"},
	}
	if err != nil || !reflect.DeepEqual(listed, want) {
		t.Errorf("listed %v, %v", listed, err)
	}
	// A file named in capitals is JSON all the same, and one with no name before its dot is
	// not.
	if _, err := ReadActionTypes([]string{written(t, "LISTS.JSON", "[")}); err == nil || !strings.Contains(err.Error(), "is not JSON") {
		t.Errorf("error %v", err)
	}
	if _, err := ReadActionTypes([]string{written(t, ".json", "- {TableName: T, ActionTypes: [A]}\n")}); err != nil {
		t.Errorf("error %v", err)
	}
}

func TestAListUnderTablesIsRead(t *testing.T) {
	document := map[string]any{"tables": []any{map[string]any{"TableName": "DeviceEvents", "ActionTypes": []any{"A"}}}}
	listed, err := ParseActionTypes(document, "x")
	if err != nil || !reflect.DeepEqual(listed, ActionTypes{"DeviceEvents": {"A"}}) {
		t.Errorf("listed %v, %v", listed, err)
	}
}

func TestAListThatIsNotOneIsAnInputError(t *testing.T) {
	for name, tc := range map[string]struct{ document, message string }{
		"not-a-list":      {`{DeviceEvents: [A]}`, "x is not a list of tables' action types"},
		"no-action-types": {`[{TableName: DeviceEvents}]`, "x: each entry needs a TableName and a list"},
		"not-an-entry":    {`[DeviceEvents]`, "x: each entry needs a TableName and a list"},
		"not-text":        {`[{TableName: DeviceEvents, ActionTypes: [1]}]`, "x: DeviceEvents's ActionTypes"},
		"no-name":         {`[{ActionTypes: [A]}]`, "x: each entry needs a TableName and a list"},
		"name-not-text":   {`[{TableName: 5, ActionTypes: [A]}]`, "x: each entry needs a TableName and a list"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseActionTypes(documentOf(t, tc.document), "x")
			if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), tc.message) {
				t.Errorf("error %v", err)
			}
		})
	}
	_, err := ParseActionTypes("text", "x")
	if hint := errs.HintOf(err); hint != `write [{"TableName": "DeviceEvents", "ActionTypes": ["AntivirusDetection", ...]}]` {
		t.Errorf("hint %q", hint)
	}
}

func TestAFileThatCannotBeReadIsAnInputError(t *testing.T) {
	for name, tc := range map[string]struct{ file, text, message string }{
		"json":  {"bad.json", "[", "is not JSON: Expecting value: line 1 column 2 (char 1)"},
		"yaml":  {"bad.yaml", "a: [", "is not YAML"},
		"empty": {"empty.yaml", "", "is not YAML: the input is empty"},
		"null":  {"null.yaml", "---\n", "is not a list"},
	} {
		t.Run(name, func(t *testing.T) {
			path := written(t, tc.file, tc.text)
			_, err := ReadActionTypes([]string{path})
			if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), tc.message) || !strings.HasPrefix(err.Error(), path) {
				t.Errorf("error %v", err)
			}
		})
	}
	if _, err := ReadActionTypes([]string{filepath.Join(t.TempDir(), "none.json")}); !errs.Is(err, errs.Input) {
		t.Errorf("error %v", err)
	}
}

func TestAStringLiteralIsReadAsKustoReadsIt(t *testing.T) {
	for name, tc := range map[string]struct{ written, held string }{
		"escapes":         {`"a\"b\\c\n"`, "a\"b\\c\n"},
		"single":          {`'it\'s'`, "it's"},
		"verbatim":        {`@"C:\x ""q"""`, `C:\x "q"`},
		"hidden-verbatim": {`h@'x''y'`, "x'y"},
		"hidden":          {`H"hidden"`, "hidden"},
		"fenced":          {"```multi\nline```", "multi\nline"},
		"tildes":          {"~~~a~~~", "a"},
		"unknown":         {`"\q"`, "q"},
		"by-its-code":     {`"\u00e9\x41\a\0\u12"`, "\u00e9A\a\x00u12"},
		// What the Python gives for a string that never ends, or is too short to hold one.
		"never-ended":   {`"abc`, "ab"},
		"only-a-quote":  {`"`, ""},
		"only-a-fence":  {"```a", ""},
		"only-verbatim": {`@"`, ""},
		"only-an-at":    {`@`, ""},
		"a-backslash":   {`"a\`, `a`},
		"other-escapes": {`"\b\f\v\t\r\x4"`, "\b\f\v\t\rx4"},
	} {
		t.Run(name, func(t *testing.T) {
			if held := literalOf(tc.written); held != tc.held {
				t.Errorf("%s holds %q, want %q", tc.written, held, tc.held)
			}
		})
	}
}

func TestAnActionTypeWithNothingAfterItIsNotAComparison(t *testing.T) {
	listed := sharedActionTypes(t)
	for _, query := range []string{
		"DeviceNetworkEvents | project ActionType",
		"DeviceNetworkEvents | where ActionType ==",
		// The column used otherwise is not a comparison.
		"DeviceNetworkEvents | summarize count() by ActionType, RemoteIP",
		// An in list that is not closed is not read, nor one that holds more than strings.
		`DeviceNetworkEvents | where ActionType in ("Nope"`,
		`DeviceNetworkEvents | where ActionType in ("Nope", wanted)`,
		`DeviceNetworkEvents | where ActionType in wanted`,
		`DeviceNetworkEvents | where ActionType == wanted`,
		// A table that is on no list could have any value.
		`CloudAppEvents | where ActionType == "Nope"`,
		`DeviceNetworkEvents | join CloudAppEvents on ActionType | where ActionType == "Nope"`,
		`EmailEvents | where ActionType == "Nope"`,
		`DeviceNetworkEvents | where ActionType != ""`,
	} {
		if found := ActionTypeProblems(query, listed); len(found) != 0 {
			t.Errorf("%s: %v", query, found)
		}
	}
}

func TestEachComparisonSaysWhatIsWrongWithItsValue(t *testing.T) {
	listed := ActionTypes{"DeviceNetworkEvents": {"ConnectionSuccess", "\u039f\u0394\u039f\u03a3"}}
	for query, want := range map[string]string{
		`DeviceNetworkEvents | where ActionType == "connectionsuccess"`:          `Defender writes "ConnectionSuccess": write it so, or compare with =~`,
		`DeviceNetworkEvents | where ActionType in ("connectionsuccess")`:        `Defender writes "ConnectionSuccess": write it so, or compare with =~`,
		`DeviceNetworkEvents | where ActionType =~ "connectionsuccess"`:          "",
		`DeviceNetworkEvents | where ActionType in~ ("connectionsuccess")`:       "",
		`DeviceNetworkEvents | where ActionType !startswith "connection"`:        "",
		`DeviceNetworkEvents | where ActionType startswith_cs "connection"`:      `no action type of DeviceNetworkEvents startswith_cs "connection"`,
		`DeviceNetworkEvents | where ActionType !endswith "Failure"`:             `no action type of DeviceNetworkEvents endswith "Failure"`,
		`DeviceNetworkEvents | where ActionType has "Success"`:                   "",
		`DeviceNetworkEvents | where ActionType contains_cs "success"`:           `no action type of DeviceNetworkEvents contains_cs "success"`,
		`DeviceNetworkEvents | where ActionType == "Zebra"`:                      `"Zebra" is not an action type of DeviceNetworkEvents, as Defender's schema lists them`,
		`DeviceNetworkEvents | where ActionType == "ConnectionSucess"`:           `"ConnectionSucess" is not an action type of DeviceNetworkEvents, as Defender's schema lists them: did you mean "ConnectionSuccess"?`,
		"DeviceNetworkEvents | where ActionType =~ \"\u03bf\u03b4\u03bf\u03c2\"": "",
		"DeviceNetworkEvents | where ActionType =~ \"\u03bf\u03b4\u03bf\u03c3\"": "\"\u03bf\u03b4\u03bf\u03c3\" is not an action type of DeviceNetworkEvents, as Defender's schema lists them",
	} {
		found := ActionTypeProblems(query, listed)
		switch {
		case want == "" && len(found) != 0:
			t.Errorf("%s: %v", query, found)
		case want != "" && (len(found) != 1 || found[0].Message != want || found[0].Rule != ActionTypeRule):
			t.Errorf("%s:\n got %v\nwant %s", query, found, want)
		}
	}
}

func TestTextIsLoweredAsPythonLowersIt(t *testing.T) {
	for text, want := range map[string]string{
		"SID History":              "sid history",
		"\u0130STANBUL":            "i\u0307stanbul",
		"\u039f\u0394\u039f\u03a3": "\u03bf\u03b4\u03bf\u03c2",
		"\u03a3":                   "\u03c3",
		"A\u03a3A":                 "a\u03c3a",
		"A\u03a3'":                 "a\u03c2'",
		"A\u03a3'B":                "a\u03c3'b",
		"A'\u03a3":                 "a'\u03c2",
		"1\u03a3":                  "1\u03c3",
		"A\u0301\u03a3\u0301 B":    "a\u0301\u03c2\u0301 b",
	} {
		if got := pythonLower(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// Python 3.13 and the Kusto engine lower 1,433 characters, by Unicode 15.1: a capital
// letter added since is kept, however new the tables this is built with. A count that is
// more means the tables here have new capitals, to be added to lateCapitals.
func TestALetterIsLoweredByTheTablesThePythonAndTheEngineHave(t *testing.T) {
	lowered := 0
	for char := rune(0); char <= unicode.MaxRune; char++ {
		if char == dottedCapitalI || lowerChar(char) != char {
			lowered++
		}
	}
	if lowered != 1433 {
		t.Errorf("%d characters are lowered, where Python 3.13 lowers 1433", lowered)
	}
	text := "\u1c89\ua7cb\ua7d2\ua7dc\U00010D50\U00016EB8 \ua7c0\ua7d0"
	want := "\u1c89\ua7cb\ua7d2\ua7dc\U00010D50\U00016EB8 \ua7c1\ua7d1"
	if got := Lowered(text); got != want || pythonLower(text) != want {
		t.Errorf("lowered %q and %q, want %q", got, pythonLower(text), want)
	}
}
