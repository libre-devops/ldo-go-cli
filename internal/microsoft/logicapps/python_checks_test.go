package logicapps

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The cases of testdata/python that read a whole document: Parse, the whole Check with
// and without Logic Apps' schema, Compare, the defaults and the tables. python_test.go
// runs them, and testdata/python.py says what each line holds.

// recorded is one record as the Python wrote it and as this test writes its own: JSON, in
// which null, "" and 0 are each themselves.
func recorded(fields ...any) string { return jsontext.Dumps(fields, 0) }

// records is each record the Python gave, written as recorded writes one.
func records(given []any) []string {
	written := make([]string, len(given))
	for index, record := range given {
		written[index] = jsontext.Dumps(record, 0)
	}
	return written
}

// orNull is text, or null where the Python has None for none.
func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// placeOrNull is a line or column, or null where the finding is not placed.
func placeOrNull(place int) any {
	if place == 0 {
		return nil
	}
	return place
}

// refusedAs is an error as the Python names the exception it raises for it.
func refusedAs(err error) string { return "InputError: " + err.Error() }

func strings2(given []any) []string {
	texts := make([]string, len(given))
	for index, item := range given {
		texts[index], _ = item.(string)
	}
	return texts
}

func parseDifferences(asked pythonCase) []string {
	want := asked.object("want")
	document, err := Parse(asked.text("text"), "<string>", asked.text("name"))
	if fault := want.object("error"); fault.Ordered != nil || err != nil {
		got := "no error"
		if err != nil {
			got = refusedAs(err)
		}
		wanted := "no error"
		if fault.Ordered != nil {
			wanted = faultWanted(fault)
		}
		return oneDifference("parse", wanted, got)
	}
	if want.at("surrogate") == true {
		return nil // half a surrogate pair, which a Go string cannot hold
	}
	values := "null"
	if document.ParameterValues != nil {
		values = jsontext.Dumps(document.ParameterValues, 0)
	}
	wantedValues := "null"
	if want.at("values") != nil {
		wantedValues = want.text("values")
	}
	differences := oneDifference("shape", want.text("shape"), document.Shape)
	differences = append(differences, oneDifference("name", want.text("name"), document.Name)...)
	differences = append(differences, oneDifference("definition", want.text("definition"), jsontext.Dumps(document.Definition, 0))...)
	differences = append(differences, oneDifference("parameter values", wantedValues, values)...)
	if want.Has("compact") {
		// What encoding/json makes of the definition, which is how a command's JSON output
		// and a request's body write one.
		var buffer bytes.Buffer
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(document.Definition); err != nil {
			return append(differences, "encoding/json: "+err.Error())
		}
		differences = append(differences, oneDifference("as encoding/json writes it", want.text("compact"), strings.TrimSuffix(buffer.String(), "\n"))...)
	}
	return differences
}

func checkDifferences(asked pythonCase) []string {
	want := asked.object("want")
	document, err := Parse(asked.text("text"), "<string>", asked.text("name"))
	if err != nil {
		return oneDifference("parse", faultWanted(want.object("error")), refusedAs(err))
	}
	if fault := want.object("error"); fault.Ordered != nil {
		return oneDifference("check", faultWanted(fault), "no error")
	}
	options := CheckOptions{Supplied: strings2(asked.list("supplied")), Connections: strings2(asked.list("connections"))}
	if callback, ok := asked.at("callback").(string); ok {
		options.CallbackTrigger = &callback
	}
	if asked.at("schema") == true {
		options.Schema = WDLSchema()
	}
	var found []string
	for _, finding := range Check(document, options) {
		found = append(found, recorded(orNull(finding.Workflow), finding.Severity, finding.Rule, finding.Message, finding.Source,
			placeOrNull(finding.Line), placeOrNull(finding.Column)))
	}
	return listDifferences("findings", records(want.list("findings")), found)
}

// listDifferences is the first record two lists differ at, and how many each holds.
func listDifferences(what string, want, got []string) []string {
	for index := 0; index < max(len(want), len(got)); index++ {
		wanted, given := "(nothing)", "(nothing)"
		if index < len(want) {
			wanted = want[index]
		}
		if index < len(got) {
			given = got[index]
		}
		if wanted != given {
			return []string{fmt.Sprintf("%s differ at %d (python has %d, go %d):\n    python %s\n    go     %s", what, index, len(want), len(got),
				cut(wanted, 700), cut(given, 700))}
		}
	}
	return nil
}

func compareDifferences(asked pythonCase) []string {
	want := asked.object("want")
	left, err := Parse(asked.text("left"), "<string>", "")
	if err == nil {
		var right Document
		if right, err = Parse(asked.text("right"), "<string>", ""); err == nil {
			var found []string
			for _, difference := range Compare(left, right, asked.at("values") == true) {
				found = append(found, recorded(difference.Path, difference.Change, jsontext.Dumps(difference.Reference, 0), jsontext.Dumps(difference.Difference, 0)))
			}
			if fault := want.object("error"); fault.Ordered != nil {
				return oneDifference("compare", faultWanted(fault), "no error")
			}
			return listDifferences("differences", records(want.list("differences")), found)
		}
	}
	return oneDifference("compare", faultWanted(want.object("error")), refusedAs(err))
}

func defaultsDifferences(asked pythonCase) []string {
	want := asked.object("want")
	document, err := Parse(asked.text("text"), "<string>", "")
	var definition yamltext.Ordered
	added := 0
	if err == nil {
		definition, added, err = WithParameterDefaults(document, asked.at("force") == true)
	}
	if fault := want.object("error"); fault.Ordered != nil || err != nil {
		got := "no error"
		if err != nil {
			got = refusedAs(err)
		}
		return oneDifference("defaults", faultWanted(want.object("error")), got)
	}
	differences := oneDifference("definition", want.text("text"), jsontext.Dumps(definition, 2))
	return append(differences, oneDifference("added", fmt.Sprint(want.at("added")), fmt.Sprint(added))...)
}

func tableDifferences(asked pythonCase) []string {
	want := asked.object("want")
	document, err := Parse(asked.text("text"), "<string>", asked.text("name"))
	if err != nil {
		return oneDifference("parse", faultWanted(want.object("error")), refusedAs(err))
	}
	var statuses, connections, references []string
	for _, status := range ParameterStatuses(document, strings2(asked.list("supplied"))) {
		statuses = append(statuses, recorded(orNull(status.Workflow), status.Name, orNull(status.Type), status.Secure, status.Satisfied,
			status.SatisfiedBy, status.Reason, status.Source))
	}
	for _, connection := range ConnectionsOf(document) {
		connections = append(connections, recorded(orNull(connection.Workflow), connection.Key, orNull(connection.ConnectionName),
			orNull(connection.ConnectionID), orNull(connection.ManagedAPIID), orNull(connection.Authentication), connection.Source,
			connection.ManagedIdentity()))
	}
	for _, reference := range ConnectionReferences(document) {
		var wired any
		if reference.Wired != nil {
			wired = *reference.Wired
		}
		used := make([]any, len(reference.UsedBy))
		for index, by := range reference.UsedBy {
			used[index] = by
		}
		references = append(references, recorded(orNull(reference.Workflow), reference.Key, used, wired, reference.Source))
	}
	differences := listDifferences("statuses", records(want.list("statuses")), statuses)
	differences = append(differences, listDifferences("connections", records(want.list("connections")), connections)...)
	return append(differences, listDifferences("references", records(want.list("references")), references)...)
}
