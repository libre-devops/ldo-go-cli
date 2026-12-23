package detections

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

var outputNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// textsIn is a list of strings as jsontext reads one.
func textsIn(held any) []string {
	listed, _ := held.([]any)
	found := []string{}
	for _, item := range listed {
		found = append(found, item.(string))
	}
	return found
}

// answerOf is a result and the rows expected of it, as a JSON object gives them.
func answerOf(t *testing.T, held any) (Result, []yamltext.Ordered) {
	t.Helper()
	object := mapping(held)
	result := Result{Columns: textsIn(valueOf(object, "columns")), Types: textsIn(valueOf(object, "types"))}
	rows, _ := valueOf(object, "rows").([]any)
	for _, row := range rows {
		result.Rows = append(result.Rows, row.([]any))
	}
	output := []yamltext.Ordered{}
	listed, _ := valueOf(object, "output").([]any)
	for _, row := range listed {
		output = append(output, row.(yamltext.Ordered))
	}
	return result, output
}

// problemsIn is what OutputProblems says of a result and its expected rows, as JSON text.
func problemsIn(t *testing.T, text string) []string {
	t.Helper()
	held, err := jsontext.Loads(text)
	if err != nil {
		t.Fatal(err)
	}
	result, output := answerOf(t, held)
	return OutputProblems(output, result, outputNow)
}

// What OutputProblems says of each case in testdata/output-rows.json is what the Python ldo
// says of it, word for word: values of every type, engines that give the types and that do
// not, and rows that match in no order.
func TestExpectedRowsAreComparedAsThePythonComparesThem(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "output-rows.json"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := jsontext.Loads(string(data))
	if err != nil {
		t.Fatal(err)
	}
	cases, _ := valueOf(mapping(file), "cases").([]any)
	if len(cases) < 1000 {
		t.Fatalf("only %d cases", len(cases))
	}
	for index, item := range cases {
		result, output := answerOf(t, item)
		want := textsIn(valueOf(mapping(item), "problems"))
		if got := OutputProblems(output, result, outputNow); !reflect.DeepEqual(got, want) {
			t.Errorf("case %d %s:\n got %q\nwant %q", index, jsontext.Dumps(item, 0), got, want)
		}
	}
}

func TestRowsMatchInAnyOrderOnTheColumnsTheyGive(t *testing.T) {
	const result = `"columns": ["Severity", "Open", "Oldest"], "types": ["string", "long", "datetime"],
		"rows": [["High", 3, "2026-12-20T06:00:00.0000000Z"], ["Low", 1, "2026-12-20T09:00:00.0000000Z"]]`
	for name, output := range map[string]string{
		"both":   `[{"Severity": "Low", "Open": 1}, {"Severity": "High"}]`,
		"times":  `[{"Oldest": "-6h"}, {"Oldest": "2026-12-20T09:00:00Z"}]`,
		"offset": `[{"Oldest": "2026-12-20T10:00:00+01:00"}]`,
	} {
		if found := problemsIn(t, "{"+result+`, "output": `+output+"}"); len(found) > 0 {
			t.Errorf("%s: %q", name, found)
		}
	}
	missed := problemsIn(t, "{"+result+`, "output": [{"Severity": "High", "Open": 2}]}`)
	want := []string{"no result row matches output[0] {Severity: High, Open: 2}; nearest: {Severity: High, Open: 3}, {Severity: Low, Open: 1}"}
	if !reflect.DeepEqual(missed, want) {
		t.Errorf("missed %q", missed)
	}
}

func TestTwoEqualExpectedRowsNeedTwoResultRows(t *testing.T) {
	const pair = `, "output": [{"a": 1}, {"a": 1}]}`
	if found := problemsIn(t, `{"columns": ["a"], "types": ["long"], "rows": [[1], [1]]`+pair); len(found) > 0 {
		t.Errorf("two rows: %q", found)
	}
	if found := problemsIn(t, `{"columns": ["a"], "types": ["long"], "rows": [[1]]`+pair); len(found) != 1 || !strings.HasPrefix(found[0], "no result row matches output[1]") {
		t.Errorf("one row: %q", found)
	}
	// A row that two expected rows match goes to the one that has no other.
	found := problemsIn(t, `{"columns": ["a", "b"], "types": ["long", "long"], "rows": [[1, 1], [1, 2]], "output": [{"a": 1}, {"a": 1, "b": 1}]}`)
	if len(found) > 0 {
		t.Errorf("shared: %q", found)
	}
}

func TestATimespanTooLongToCountIsText(t *testing.T) {
	for _, text := range []string{"99999999999999999999.00:00:00", "9999999999999.00:00:00", "0:0:99999999999999999999"} {
		if spanOf(text) != text {
			t.Errorf("%s is %v", text, spanOf(text))
		}
	}
	if long := spanOf("30:00:00"); long != (spanParts{seconds: 108000}) {
		t.Errorf("thirty hours is %v", long)
	}
}
